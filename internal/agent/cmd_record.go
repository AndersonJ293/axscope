package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/AndersonJ293/axscope/internal/browser"
	"github.com/AndersonJ293/axscope/internal/protocol"
)

// record starts, stops and lists video recordings. Each one follows the tab it
// started on (tab= or the active one), so several tabs record at once and
// switching the active tab does not move a recording.
func (a *Agent) record(ctx context.Context, sess *browser.Session, req protocol.Request) protocol.Response {
	action := req.String("action")
	switch action {
	case "start":
		tab, err := a.recordTab(sess, req.String("tab"))
		if err != nil {
			return protocol.Fail(err)
		}
		if _, err := sess.StartRecording(ctx, tab, req.Int("fps", 30)); err != nil {
			return protocol.Fail(err)
		}
		return ok(fmt.Sprintf("ok: recording tab %s (stop with `record stop <file.mp4> tab=%s`)",
			tabRef(sess, tab.TargetID), tab.TargetID))
	case "stop":
		path := req.String("path")
		if path == "" {
			return protocol.Fail(fmt.Errorf("usage: axscope record stop <file.mp4|.webm|.gif> [tab=<ref>]"))
		}
		targetID, err := a.stopTarget(sess, req.String("tab"))
		if err != nil {
			return protocol.Fail(err)
		}
		frames, length, err := sess.StopRecording(ctx, targetID, path)
		if err != nil {
			return protocol.Fail(err)
		}
		return ok(fmt.Sprintf("ok: %s (%s, %d frames)", path, length.Round(100*time.Millisecond), frames))
	case "", "status":
		recs := sess.Recordings()
		if len(recs) == 0 {
			return ok("(not recording)")
		}
		var b strings.Builder
		for _, r := range recs {
			fmt.Fprintf(&b, "%s — %s, %d frames\n", tabRef(sess, r.TargetID), r.Elapsed.Round(time.Second), r.Frames)
		}
		return ok(strings.TrimRight(b.String(), "\n"))
	}
	return protocol.Fail(fmt.Errorf("usage: axscope record start|stop|status"))
}

func (a *Agent) recordTab(sess *browser.Session, ref string) (*browser.Tab, error) {
	if ref == "" {
		return sess.Active()
	}
	return sess.Ready(ref)
}

// stopTarget names the recording to stop: tab= (a ref, or the id of a tab
// already closed), the only one running, or the active tab's.
func (a *Agent) stopTarget(sess *browser.Session, ref string) (string, error) {
	recs := sess.Recordings()
	if ref != "" {
		if tab, err := sess.Find(ref); err == nil {
			return tab.TargetID, nil
		}
		return ref, nil
	}
	if len(recs) == 1 {
		return recs[0].TargetID, nil
	}
	tab, err := sess.Active()
	if err != nil {
		return "", err
	}
	if len(recs) > 1 {
		for _, r := range recs {
			if r.TargetID == tab.TargetID {
				return r.TargetID, nil
			}
		}
		return "", fmt.Errorf("%d tabs are recording; name one with tab=", len(recs))
	}
	return tab.TargetID, nil
}
