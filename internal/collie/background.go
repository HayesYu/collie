package collie

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"time"
)

// An agent that has stopped may still have work going: Antigravity sets a
// timer or subagent and ends its turn, Claude leaves a shell or agent running
// in the background, Codex keeps a background terminal running. herdr calls
// that done or idle; the agent's footer says "1 task(s)", "1 background task",
// "1 timer running", etc. Such an agent shows as waiting.

var bgFooter = regexp.MustCompile(
	`(?i)(\b[1-9]\d*\s+(?:background\s+(?:task|shell|job|agent|subagent|timer|terminal)s?\b|task\(s\)|timer\(s\)|subagent\(s\)|agent\(s\)|(?:tasks?|jobs?|shells?|agents?|subagents?|timers?|terminals?|monitors?)\s+(?:still\s+)?running\b|active\s+timers?\b|local\s+agents?\b|running\s+(?:tasks?|jobs?|shells?|agents?|subagents?|timers?|terminals?|monitors?)\b)` +
		`|\bbackground\s+(?:task|shell|job|agent|subagent|timer|terminal)s?\s+(?:still\s+)?running\b|\btimer\s+(?:running|active|pending)\b)`,
)

// claudeBgShellFooterRe matches Claude Code's bottom status footer when one or
// more background shells or monitors are still running while the main REPL
// prompt is idle (e.g. "1 shell still running", "2 shells still running",
// "· 1 shell · ↓ to manage", "· 1 monitor · ↓ to manage").
var claudeBgShellFooterRe = regexp.MustCompile(
	`(?i)(?:\b[1-9]\d*\s+(?:shells?|monitors?)\s+still\s+running\b|·\s*[1-9]\d*\s+(?:shells?|monitors?)\s*·\s*↓\s*to\s+manage)`,
)

var bgPromptLineRe = regexp.MustCompile(`^[❯›>](?:\s|$)`)

// bgAbovePromptStatusRe matches an explicit status-bar line immediately above
// a footerless bare prompt (e.g. "status: 1 timer running\n> " or
// "1 background task running · ↓ to view\n❯ "), while rejecting ordinary
// assistant/summary prose above an idle prompt (e.g. "Summary: 1 background
// task running on another host").
var bgAbovePromptStatusRe = regexp.MustCompile(
	`(?i)^(?:(?:status\s*:\s*)|(?:[⏵·•✻✽]\s*)*)(?:[1-9]\d*\s+(?:background\s+(?:task|shell|job|agent|subagent|timer|terminal)s?(?:\s+(?:still\s+)?running)?|task\(s\)|timer\(s\)|subagent\(s\)|agent\(s\)|(?:tasks?|jobs?|shells?|agents?|subagents?|timers?|terminals?|monitors?)\s+(?:still\s+)?running|active\s+timers?|local\s+agents?|running\s+(?:tasks?|jobs?|shells?|agents?|subagents?|timers?|terminals?|monitors?))|background\s+(?:task|shell|job|agent|subagent|timer|terminal)s?\s+(?:still\s+)?running|timer\s+(?:running|active|pending)|[1-9]\d*\s+(?:shells?|monitors?)\s*·\s*↓\s*to\s+manage)(?:\s*[·•|].*)?$`,
)

func matchBottomFooter(screen string, match func(string) bool) bool {
	lines := bottomNonEmptyLines(screen, 5)
	sawFooter := false
	abovePrompt := false
	for _, l := range lines {
		if bgPromptLineRe.MatchString(l) {
			if sawFooter || abovePrompt {
				break
			}
			abovePrompt = true
			continue
		}
		if strings.HasPrefix(l, "●") || strings.HasPrefix(l, "⏺") {
			if abovePrompt {
				break
			}
			continue
		}
		if abovePrompt {
			if bgAbovePromptStatusRe.MatchString(l) && match(l) {
				return true
			}
			break
		}
		sawFooter = true
		if match(l) {
			return true
		}
	}
	return false
}

// hasBackground looks at the bottom status area of a screen (skipping box
// borders and assistant prose above the prompt when a footer is present) to
// detect running background tasks, shells, subagents, or timers.
func hasBackground(screen string) bool {
	return matchBottomFooter(screen, func(l string) bool {
		return bgFooter.MatchString(l) || claudeBgShellFooterRe.MatchString(l)
	})
}

// hasClaudeBackgroundShell reports whether Claude Code's bottom status footer
// shows an active background shell still running beneath an idle prompt.
func hasClaudeBackgroundShell(screen string) bool {
	return matchBottomFooter(screen, claudeBgShellFooterRe.MatchString)
}

var bgSeen = struct {
	sync.Mutex
	m map[string]bgEntry
}{m: map[string]bgEntry{}}

type bgEntry struct {
	on   bool
	at   time.Time
	busy bool
}

// waiting says whether a stopped agent has background work, from a look at
// its screen at most every few seconds; the look itself happens off the
// caller's path, so the state stream never waits on a screen read.
func (s *Server) waiting(pane, status string) bool {
	if status != "done" && status != "idle" {
		return false
	}
	bgSeen.Lock()
	defer bgSeen.Unlock()
	e := bgSeen.m[pane]
	if !e.busy && time.Since(e.at) > 4*time.Second {
		e.busy = true
		bgSeen.m[pane] = e
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			on := false
			if r, err := s.herdr.Read(ctx, pane, "detection", "text", 0); err == nil {
				on = hasBackground(r.Text)
			}
			bgSeen.Lock()
			bgSeen.m[pane] = bgEntry{on: on, at: time.Now()}
			if len(bgSeen.m) > 500 {
				for k, v := range bgSeen.m {
					if time.Since(v.at) > 10*time.Minute {
						delete(bgSeen.m, k)
					}
				}
			}
			bgSeen.Unlock()
		}()
	}
	return e.on
}
