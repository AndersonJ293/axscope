// Video recording: each recording follows one tab through Page.startScreencast
// and is assembled with ffmpeg when it stops. Recordings of different tabs run
// at the same time and never mix: a frame belongs to the CDP session of the tab
// it came from, whatever tab is active or in front.
package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// videoFlag is injected into every new document of a recorded tab, after the
// overlay script: the overlay rebuilt by a navigation comes back in video mode.
const videoFlag = `window.__axscopeVideo = true; window.__axscope && window.__axscope.video && window.__axscope.video(true);`

// recFrame is one screencast frame on disk and when the browser painted it.
type recFrame struct {
	path string
	at   float64   // seconds, the browser's own clock
	wall time.Time // when it arrived here
}

// Recording is a running capture of one tab.
type Recording struct {
	TargetID string
	sid      string
	dir      string
	fps      int
	// maxIdle caps how long one frame stays on screen in the video, so the
	// stretches where nothing changed are cut; 0 keeps the real time.
	maxIdle float64
	started time.Time

	mu      sync.Mutex
	frames  []recFrame
	lastErr error
	off     func()
	script  string // the videoFlag identifier, removed on stop
	stopped bool
}

// RecordingInfo is what `record status` reports.
type RecordingInfo struct {
	TargetID string
	Frames   int
	Elapsed  time.Duration
}

func (s *Session) recording(targetID string) *Recording {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recs[targetID]
}

// Recordings lists the running recordings.
func (s *Session) Recordings() []RecordingInfo {
	s.mu.Lock()
	recs := make([]*Recording, 0, len(s.recs))
	for _, r := range s.recs {
		recs = append(recs, r)
	}
	s.mu.Unlock()
	out := make([]RecordingInfo, 0, len(recs))
	for _, r := range recs {
		r.mu.Lock()
		out = append(out, RecordingInfo{TargetID: r.TargetID, Frames: len(r.frames), Elapsed: time.Since(r.started)})
		r.mu.Unlock()
	}
	return out
}

// StartRecording begins capturing the tab. It fails when ffmpeg is missing, so
// the agent learns it before acting rather than at the end.
func (s *Session) StartRecording(ctx context.Context, tab *Tab, fps int, maxIdle time.Duration) (*Recording, error) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return nil, errors.New("record needs ffmpeg on the PATH (install it with your package manager)")
	}
	if s.recording(tab.TargetID) != nil {
		return nil, fmt.Errorf("tab %s is already recording; `record stop <path>` first", tab.TargetID)
	}
	if fps <= 0 {
		fps = 30
	}
	dir, err := os.MkdirTemp("", "axscope-rec-*")
	if err != nil {
		return nil, err
	}
	r := &Recording{TargetID: tab.TargetID, sid: tab.SessionID, dir: dir, fps: fps, maxIdle: maxIdle.Seconds(), started: time.Now()}

	r.off = s.client.On("Page.screencastFrame", func(params json.RawMessage, sid string) {
		if sid != r.sid {
			return
		}
		var p struct {
			Data      string `json:"data"`
			SessionID int    `json:"sessionId"`
			Metadata  struct {
				Timestamp float64 `json:"timestamp"`
			} `json:"metadata"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		// The ack is a Send, and this handler runs on the read loop.
		go func() {
			_, _ = s.client.Send(s.ctx, "Page.screencastFrameAck", map[string]any{"sessionId": p.SessionID}, r.sid)
		}()
		r.add(p.Data, p.Metadata.Timestamp)
	})

	var added struct {
		Identifier string `json:"identifier"`
	}
	if s.client.SendJSON(ctx, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": videoFlag}, r.sid, &added) == nil {
		r.script = added.Identifier
	}
	_, _ = s.client.Send(ctx, "Runtime.evaluate", map[string]any{"expression": videoFlag}, r.sid)

	if _, err := s.client.Send(ctx, "Page.startScreencast", map[string]any{
		"format": "jpeg", "quality": 90, "everyNthFrame": 1,
	}, r.sid); err != nil {
		r.cleanup(ctx, s)
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("screencast: %w", err)
	}
	s.mu.Lock()
	s.recs[tab.TargetID] = r
	s.mu.Unlock()
	return r, nil
}

func (r *Recording) add(data string, at float64) {
	b, err := base64.StdEncoding.DecodeString(data)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return
	}
	if err != nil {
		r.lastErr = err
		return
	}
	if at == 0 {
		at = float64(time.Now().UnixMicro()) / 1e6
	}
	path := filepath.Join(r.dir, fmt.Sprintf("%07d.jpg", len(r.frames)))
	if err := os.WriteFile(path, b, 0o644); err != nil {
		r.lastErr = err
		return
	}
	r.frames = append(r.frames, recFrame{path: path, at: at, wall: time.Now()})
}

// cleanup stops the screencast and takes the overlay out of video mode. Best
// effort: a tab already closed has nothing left to stop.
func (r *Recording) cleanup(ctx context.Context, s *Session) {
	if r.off != nil {
		r.off()
	}
	_, _ = s.client.Send(ctx, "Page.stopScreencast", map[string]any{}, r.sid)
	if r.script != "" {
		_, _ = s.client.Send(ctx, "Page.removeScriptToEvaluateOnNewDocument", map[string]any{"identifier": r.script}, r.sid)
	}
	_, _ = s.client.Send(ctx, "Runtime.evaluate", map[string]any{
		"expression": `window.__axscopeVideo = false; window.__axscope && window.__axscope.video && window.__axscope.video(false);`,
	}, r.sid)
}

// StopRecording ends the tab's capture and writes the video to path. The
// extension (.mp4, .webm, .gif…) picks the format.
func (s *Session) StopRecording(ctx context.Context, targetID, path string) (int, time.Duration, error) {
	r := s.recording(targetID)
	if r == nil {
		return 0, 0, fmt.Errorf("tab %s is not recording", targetID)
	}
	s.mu.Lock()
	delete(s.recs, targetID)
	s.mu.Unlock()
	r.cleanup(ctx, s)

	r.mu.Lock()
	r.stopped = true
	frames := append([]recFrame(nil), r.frames...)
	r.mu.Unlock()
	defer os.RemoveAll(r.dir)

	if len(frames) == 0 {
		return 0, 0, errors.New("no frame arrived: the tab painted nothing while it recorded (a minimized window does not paint)")
	}
	// The last frame lasts until the stop: the screencast only sends a frame
	// when the screen changes, so a still ending would otherwise be cut.
	last := frames[len(frames)-1]
	end := last.at + time.Since(last.wall).Seconds()
	list, total := concatList(frames, end, r.maxIdle)
	listPath := filepath.Join(r.dir, "frames.txt")
	if err := os.WriteFile(listPath, []byte(list), 0o644); err != nil {
		return 0, 0, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return 0, 0, err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return 0, 0, err
	}
	w, h := frameSize(frames[0].path)
	cmd := exec.CommandContext(ctx, "ffmpeg", ffmpegArgs(listPath, abs, r.fps, w, h)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return 0, 0, fmt.Errorf("ffmpeg: %v: %s", err, tail(string(out), 600))
	}
	return len(frames), time.Duration(total * float64(time.Second)), nil
}

// concatList writes ffmpeg's concat demuxer list: each frame held until the
// next one, the last until end. The last file is repeated, without a duration,
// as the demuxer asks, or its duration is dropped.
func concatList(frames []recFrame, end, maxIdle float64) (string, float64) {
	var b strings.Builder
	b.WriteString("ffconcat version 1.0\n")
	total := 0.0
	for i, f := range frames {
		next := end
		if i+1 < len(frames) {
			next = frames[i+1].at
		}
		d := next - f.at
		if d < 0.001 {
			d = 0.001
		}
		if maxIdle > 0 && d > maxIdle {
			d = maxIdle
		}
		total += d
		fmt.Fprintf(&b, "file '%s'\nduration %.6f\n", filepath.Base(f.path), d)
	}
	fmt.Fprintf(&b, "file '%s'\n", filepath.Base(frames[len(frames)-1].path))
	return b.String(), total
}

// ffmpegArgs turns the frame list into a constant-rate video. Every frame is
// fitted to the first one's size (a resize mid-recording keeps one size) with
// even sides, which h264 requires.
func ffmpegArgs(list, out string, fps, w, h int) []string {
	// The JPEG frames are full range. Most players (browsers, phones,
	// messaging apps) ignore a full-range flag in H.264 and read it as TV
	// range, which pushes every light tone to white; converting to TV range
	// with BT.709 and tagging it plays the same everywhere.
	const color = "in_range=pc:out_range=tv:out_color_matrix=bt709"
	fit := "scale=trunc(iw/2)*2:trunc(ih/2)*2:" + color
	if w > 0 && h > 0 {
		w, h = w/2*2, h/2*2
		fit = fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease:%s,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:white,setsar=1", w, h, color, w, h)
	}
	tags := []string{"-color_range", "tv", "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709"}
	args := []string{"-y", "-hide_banner", "-loglevel", "error", "-f", "concat", "-safe", "0", "-i", list}
	switch strings.ToLower(filepath.Ext(out)) {
	case ".gif":
		return append(args, "-vf",
			fmt.Sprintf("fps=%d,%s,split[a][b];[a]palettegen[p];[b][p]paletteuse", min(fps, 15), fit),
			out)
	case ".webm":
		args = append(args, "-vf", fmt.Sprintf("fps=%d,%s,format=yuv420p", fps, fit),
			"-c:v", "libvpx-vp9", "-b:v", "0", "-crf", "32")
		return append(append(args, tags...), out)
	default:
		args = append(args, "-vf", fmt.Sprintf("fps=%d,%s,format=yuv420p", fps, fit),
			"-c:v", "libx264", "-preset", "medium", "-crf", "20", "-movflags", "+faststart")
		return append(append(args, tags...), out)
	}
}

// frameSize reads a JPEG's dimensions; 0, 0 when it cannot.
func frameSize(path string) (int, int) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	cfg, err := jpeg.DecodeConfig(f)
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return "…" + s[len(s)-n:]
	}
	return s
}
