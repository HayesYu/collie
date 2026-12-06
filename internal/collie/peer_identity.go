package collie

// Pals identity-card sync for #t17085.
//
// The peer protocol carries one optional lightweight identity field,
// `avatar`, through four additive carriers:
//
//   - pair accept request/response (both sides exchange their current avatar),
//   - pair activate request/response (approver + activated peer refresh),
//   - GET /api/peer/ping response (fresh snapshot on every ping),
//   - inbox message metadata (every sent message stamps the sender's avatar),
//   - and the dedicated authenticated POST /api/peer/card push used right
//     after the owner saves a new avatar.
//
// Every inbound value goes through SanitizePeerAvatar: the same MIME
// whitelist (png/jpeg/webp data URLs only), strict base64 decode, 64 KiB
// decoded cap and magic-byte container sniffing as the local identity
// endpoint. A malicious or oversized value collapses to "" (default border
// collie) and never breaks sync. Older nodes omit the field entirely, which
// decodes to "" and falls back to the default mark — full backward
// compatibility.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// PeerCardPayload is the explicit "Collie 名片" avatar push body. It is
// accepted on the authenticated peer surface (an active peer token only).
type PeerCardPayload struct {
	HubID  string `json:"hub_id"`
	Avatar string `json:"avatar,omitempty"`
}

// localAssistantAvatar reads this Hub's custom assistant avatar from the
// identity kv rows and returns the canonical data URL ("" when the default
// border-collie mark is in use).
func (pm *PeerManager) localAssistantAvatar() string {
	if pm == nil || pm.db == nil {
		return ""
	}
	var avatar string
	_ = pm.db.QueryRow(`SELECT v FROM kv WHERE k = ?`, kvIdentityAvatar).Scan(&avatar)
	return SanitizePeerAvatar(avatar)
}

// HandleCard ingests a peer's explicit card avatar push and refreshes the
// stored peer row.
func (pm *PeerManager) HandleCard(p *Peer, card PeerCardPayload) (map[string]any, int) {
	if p == nil {
		return map[string]any{"error": "unauthorized"}, http.StatusUnauthorized
	}
	if _, _, enabled := pm.Identity(); !enabled {
		return map[string]any{"error": "peer inbox paused"}, http.StatusForbidden
	}
	// The authenticated token already identifies the peer row; a mismatched
	// hub_id in the body is a protocol violation rather than a sync.
	if h := strings.TrimSpace(card.HubID); h != "" && h != p.HubID {
		return map[string]any{"error": "card hub_id mismatch"}, http.StatusBadRequest
	}
	avatar := SanitizePeerAvatar(card.Avatar)
	if err := pm.SetPeerAvatar(p.ID, avatar); err != nil {
		return map[string]any{"error": "persist peer avatar failed"}, http.StatusInternalServerError
	}
	return map[string]any{"ok": true, "avatar": avatar}, http.StatusOK
}

// PushCardToPeer sends this Hub's avatar card to one active peer over
// POST /api/peer/card, trying the peer's advertised addresses in order.
// The caller supplies the avatar (already canonical); an empty string means
// "restore default" and is sent as an omitted field.
func (pm *PeerManager) PushCardToPeer(ctx context.Context, p *Peer, avatar string) error {
	if pm == nil {
		return errors.New("nil peer manager")
	}
	if p == nil {
		return errors.New("nil peer")
	}
	card := PeerCardPayload{HubID: pm.hubID, Avatar: SanitizePeerAvatar(avatar)}
	raw, _ := json.Marshal(card)
	if normalizePeerLinkMode(p.LinkMode) == peerLinkPullServer {
		return pm.enqueueOutboxCard(p.ID, raw)
	}
	outTok := ""
	if pm.secrets != nil {
		outTok = pm.secrets.GetKey("peer:"+p.ID, "outbound_token")
	}
	if outTok == "" {
		return errors.New("缺少出站令牌，请重新配对")
	}

	client := newPeerHTTPClient(4 * time.Second)
	var lastErr error
	for _, addr := range p.Addrs {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, addr+"/api/peer/card", bytes.NewReader(raw))
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("Authorization", "Bearer "+outTok)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, peerMaxReqBytes))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var ack struct {
				OK bool `json:"ok"`
			}
			_ = json.Unmarshal(body, &ack)
			if ack.OK {
				return nil
			}
			lastErr = fmt.Errorf("peer card rejected: %s", strings.TrimSpace(string(body)))
			continue
		}
		lastErr = fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if lastErr == nil {
		lastErr = errors.New("所有地址均不可达")
	}
	return lastErr
}

// peerCard is the HTTP handler for POST /api/peer/card.
func (s *Server) peerCard(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p := peerFromCtx(r)
	if p == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	var card PeerCardPayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, peerMaxReqBytes)).Decode(&card); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid or oversized JSON body"})
		return
	}
	resp, code := s.sup.peerManager().HandleCard(p, card)
	writeJSON(w, code, resp)
}

// broadcastIdentityToPals fan-outs the freshly saved identity avatar to every
// active pal asynchronously. Best-effort: the local save has already succeeded,
// and the handshake / ping / message-metadata carriers refresh avatars for
// peers that miss the immediate push (offline or older builds). The nickname
// is intentionally local-only for this restrained edition; the pals wire
// carries the avatar field per #t17085.
func (s *Server) broadcastIdentityToPals(_ string, avatar string) {
	if s == nil {
		return
	}
	pm := s.sup.peerManager()
	if pm == nil {
		return
	}
	peers, err := pm.ListPeers()
	if err != nil {
		log.Printf("identity broadcast: list peers: %v", err)
		return
	}
	canonical := SanitizePeerAvatar(avatar)
	for _, p := range peers {
		if p == nil || p.Status != "active" {
			continue
		}
		go func(p *Peer) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := pm.PushCardToPeer(ctx, p, canonical); err != nil {
				log.Printf("identity card push to pal %s failed: %v", p.ID, err)
			}
		}(p)
	}
}
