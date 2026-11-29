package agent

import (
	"context"
	"fmt"
	"strconv"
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
		idle, err := recordIdle(req.String("idle"))
		if err != nil {
			return protocol.Fail(err)
		}
		if _, err := sess.StartRecording(ctx, tab, req.Int("fps", 30), idle); err != nil {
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

// recordIdle reads idle=: how long a still screen may last in the video
// (seconds, 0.5 by default), or keep for the real time.
func recordIdle(v string) (time.Duration, error) {
	switch v {
	case "":
		return 500 * time.Millisecond, nil
	case "keep", "0":
		return 0, nil
	}
	sec, err := strconv.ParseFloat(strings.TrimSuffix(v, "s"), 64)
	if err != nil || sec < 0 {
		return 0, fmt.Errorf("idle= takes seconds (0.5) or keep, not %q", v)
	}
	return time.Duration(sec * float64(time.Second)), nil
}
