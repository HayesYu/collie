package collie

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"
)

const (
	hubRestartDrainTimeout = 1500 * time.Millisecond
	kvHubRestartCheckpoint = "hub_restart_checkpoint"
)

// Disk state handed to the next executable in this process. PID and version
// keep an abandoned cutover from restoring old acknowledgements on a cold start.
type hubRestartCheckpoint struct {
	PID          int                        `json:"pid"`
	Version      string                     `json:"version"`
	Turn         routerActiveTurnCheckpoint `json:"turn"`
	AskedChat    bool                       `json:"asked_chat"`
	PendingAck   []pendingRouterDelivery    `json:"pending_ack,omitempty"`
	Retries      int                        `json:"retries,omitempty"`
	RetryAt      time.Time                  `json:"retry_at,omitempty"`
	RetryWasChat bool                       `json:"retry_was_chat,omitempty"`
}

func (sp *Super) hubRestartCheckpointLocked(target string) *hubRestartCheckpoint {
	return &hubRestartCheckpoint{
		PID: os.Getpid(), Version: target,
		Turn: routerActiveTurnCheckpoint{
			AskedAt:      sp.routerAskedAt,
			PaneID:       sp.routerTurnPane,
			Session:      sp.routerTurnSession,
			PreUserCnt:   sp.routerTurnPreUserCnt,
			Triggers:     append([]string(nil), sp.routerTurnTriggers...),
			DeliverAfter: cloneDeliverAfter(sp.routerTurnDeliverAfter),
		},
		AskedChat:    sp.routerAskedChat,
		PendingAck:   append([]pendingRouterDelivery(nil), sp.routerPendingAck...),
		Retries:      sp.routerRetries,
		RetryAt:      sp.routerRetryNextAt,
		RetryWasChat: sp.routerRetryWasChat,
	}
}

func (sp *Super) loadHubRestartCheckpointLocked() bool {
	if sp.db == nil {
		return false
	}
	var raw string
	if sp.db.QueryRow(`SELECT v FROM kv WHERE k=?`, kvHubRestartCheckpoint).Scan(&raw) != nil {
		return false
	}
	if _, err := sp.db.Exec(`DELETE FROM kv WHERE k=?`, kvHubRestartCheckpoint); err != nil {
		log.Printf("clear Hub restart checkpoint: %v", err)
	}
	var cp hubRestartCheckpoint
	if json.Unmarshal([]byte(raw), &cp) != nil || cp.PID != os.Getpid() || cp.Version != version {
		return false
	}
	sp.routerAskedAt = cp.Turn.AskedAt
	sp.routerAskedChat = cp.AskedChat
	sp.routerTurnTriggers = cp.Turn.Triggers
	sp.routerTurnDeliverAfter = cp.Turn.DeliverAfter
	sp.routerTurnPane = cp.Turn.PaneID
	sp.routerTurnSession = cp.Turn.Session
	sp.routerTurnPreUserCnt = cp.Turn.PreUserCnt
	sp.routerPendingAck = cp.PendingAck
	for _, ack := range cp.PendingAck {
		sp.routerAckSeq = max(sp.routerAckSeq, ack.Seq)
		sp.recordRouterPromptLocked(ack.Prompt)
	}
	sp.routerRetries = cp.Retries
	sp.routerRetryNextAt = cp.RetryAt
	sp.routerRetrying = !cp.RetryAt.IsZero()
	sp.routerRetryWasChat = cp.RetryWasChat
	if !cp.Turn.AskedAt.IsZero() || len(cp.PendingAck) > 0 {
		cp.Turn.hotRestart = true
		sp.routerRestoredTurn = &cp.Turn
	}
	return true
}

func (sp *Super) finishHubDelivery() {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.hubDeliveries--
	if sp.hubDeliveries == 0 && sp.hubDeliveriesDrained != nil {
		close(sp.hubDeliveriesDrained)
		sp.hubDeliveriesDrained = nil
	}
}

func (sp *Super) waitForHubDeliveries(ctx context.Context) error {
	sp.mu.Lock()
	if sp.hubDeliveries == 0 {
		sp.mu.Unlock()
		return nil
	}
	drained := make(chan struct{})
	sp.hubDeliveriesDrained = drained
	sp.mu.Unlock()
	defer func() {
		sp.mu.Lock()
		if sp.hubDeliveriesDrained == drained {
			sp.hubDeliveriesDrained = nil
		}
		sp.mu.Unlock()
	}()
	select {
	case <-drained:
		return nil
	case <-ctx.Done():
		return errors.New("投递尚未完成，请稍后重试更新")
	}
}

func (sp *Super) resumeRouterRetryLocked() {
	if sp.routerRetrying && sp.routerRetryTimer == nil && !sp.routerRetryNextAt.IsZero() {
		sp.scheduleRouterRetryLocked(max(0, time.Until(sp.routerRetryNextAt)), sp.routerRetryWasChat)
	}
}

func (sp *Super) releaseHubRestartLocked() {
	sp.hubUpdating = false
	sp.resumeRouterRetryLocked()
}

// cutOverHub runs with the restart reservation and selfUpdateMu held. A
// bounded drain covers RPCs and their SQLite-visible outcomes together.
func (s *Server) cutOverHub(staged, exe, target string, acknowledge func()) error {
	sp := s.sup
	ctx, cancel := context.WithTimeout(context.Background(), hubRestartDrainTimeout)
	defer cancel()
	if err := sp.waitForHubDeliveries(ctx); err != nil {
		return err
	}
	if s.auths != nil {
		s.auths.save()
	}

	sp.flushMu.Lock()
	defer sp.flushMu.Unlock()
	for {
		// The checkpoint and trigger changes must commit in the same SQLite
		// transaction. Ingress can continue until the last snapshot is ready.
		if sp.db != nil {
			err := sp.flushLocked(true, func(snap *State) {
				snap.hubRestart = sp.hubRestartCheckpointLocked(target)
			}, nil)
			if err != nil {
				return fmt.Errorf("保存 Hub 状态失败：%w", err)
			}
		}
		sp.mu.Lock()
		if ctx.Err() != nil {
			sp.mu.Unlock()
			return errors.New("保存 Hub 状态超时，请稍后重试更新")
		}
		if !sp.dirty || sp.db == nil {
			break
		}
		sp.mu.Unlock()
	}
	defer sp.mu.Unlock()

	// Hold the final snapshot stable through exec so an ingress request
	// cannot acknowledge a write against memory that is about to go away.
	if err := os.Rename(staged, exe); err != nil {
		return &updateFileError{dir: filepath.Dir(exe), err: err}
	}
	if acknowledge != nil {
		acknowledge()
	}
	log.Printf("hub update %s → %s; restarting", version, target)
	execUpdated(exe)
	return nil
}
