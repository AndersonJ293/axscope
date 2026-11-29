// Tab registry: discovery, attachment on demand and switching the active tab.
package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
)

// remember registers a tab without attaching to it.
func (s *Session) remember(targetID, url, title string) *Tab {
	tab, _ := s.rememberNew(targetID, url, title)
	return tab
}

// rememberNew registers a tab and reports whether the session had not seen it.
func (s *Session) rememberNew(targetID, url, title string) (*Tab, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tab, ok := s.tabs[targetID]; ok {
		if url != "" {
			tab.URL = url
		}
		if title != "" {
			tab.Title = title
		}
		return tab, false
	}
	tab := &Tab{
		TargetID: targetID,
		URL:      url,
		Title:    title,
		ready:    make(chan struct{}),
	}
	s.tabs[targetID] = tab
	s.order = append(s.order, targetID)
	if s.canActivate(targetID) {
		s.active = targetID
	}
	return tab, true
}

// pageOpened makes a tab the page opened itself the active one: an apply flow that
// opens a new tab is the common case, and without this the next command acts on
// the page the agent just left. The tabs known when the session was built are
// ignored (`setDiscoverTargets` re-announces every open one), and the daemon's own
// newtab/open already selects explicitly.
func (s *Session) pageOpened(targetID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.booted || s.bootSet[targetID] {
		return
	}
	s.active = targetID
}

// canActivate decides whether the tab can become active: only the one that was
// stored, or any one when there is no preference.
func (s *Session) canActivate(targetID string) bool {
	return s.active == "" && (s.prefActive == "" || targetID == s.prefActive)
}

// attachTarget attaches to a registered tab a single time; it blocks on a Send,
// so never call it from the read loop.
func (s *Session) attachTarget(targetID, url, title string) {
	s.mu.Lock()
	tab := s.tabs[targetID]
	if tab == nil {
		tab = &Tab{TargetID: targetID, URL: url, Title: title, ready: make(chan struct{})}
		s.tabs[targetID] = tab
		s.order = append(s.order, targetID)
		if s.canActivate(targetID) {
			s.active = targetID
		}
	}
	if tab.SessionID != "" || s.attaching[targetID] || tab.tried {
		s.mu.Unlock()
		return
	}
	tab.tried = true
	s.attaching[targetID] = true
	s.mu.Unlock()

	var res struct {
		SessionID string `json:"sessionId"`
	}
	err := s.client.SendJSON(s.ctx, "Target.attachToTarget",
		map[string]any{"targetId": targetID, "flatten": true}, "", &res)

	s.mu.Lock()
	delete(s.attaching, targetID)
	if err == nil && res.SessionID != "" {
		tab.SessionID = res.SessionID
	}
	s.mu.Unlock()

	if err != nil || res.SessionID == "" {
		tab.initErr = fmt.Errorf("could not attach to the tab: %v", err)
		tab.finish()
		return
	}
	go func() {
		tab.initErr = s.initTab(tab)
		tab.finish()
	}()
}

func (s *Session) has(targetID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.tabs[targetID]
	return ok
}

// subframeRequest is a request made by an iframe, not by the page. Only the
// page's own requests count as its work in flight: a cross-origin iframe
// reports the end of its loads in its own session — reCAPTCHA's anchor document
// and its webworker.js looked open here until longLived, so the first five
// seconds of every page with reCAPTCHA paid the settle cap on each action. A
// same-origin iframe's fetches no longer hold an action back either; `wait`
// by text or --change is how to wait for what an iframe loads. An unknown main
// frame counts every request: waiting too much beats not waiting at all.
func subframeRequest(frameID, mainFrame string) bool {
	return frameID != "" && mainFrame != "" && frameID != mainFrame
}

// setMainFrame records the tab's main frame id; "" leaves it unknown.
func (s *Session) setMainFrame(sid, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mainFrame[sid] = id
}

func (s *Session) mainFrameOf(sid string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mainFrame[sid]
}

func (s *Session) initTab(tab *Tab) error {
	sid := tab.SessionID
	for _, method := range []string{
		"Page.enable", "Runtime.enable", "Network.enable",
		"DOM.enable", "Accessibility.enable", "Log.enable",
	} {
		if _, err := s.client.Send(s.ctx, method, map[string]any{}, sid); err != nil {
			return fmt.Errorf("%s: %w", method, err)
		}
	}
	// A background tab receives no Input events, so a click would silently answer
	// "did not reach"; emulating focus lets it accept input without activating the
	// tab, which would steal the tab the user is on. Best effort: an engine
	// without the domain still works, only with the old limitation.
	_, _ = s.client.Send(s.ctx, "Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}, sid)
	if err := s.Presenter.Install(s.ctx, s.client, sid); err != nil {
		return fmt.Errorf("overlay: %w", err)
	}
	// Best effort: without the log, `wait --change` only sees what changes
	// after it starts, as before.
	_ = s.installMutations(sid)

	var tree struct {
		FrameTree struct {
			Frame struct {
				ID string `json:"id"`
			} `json:"frame"`
		} `json:"frameTree"`
	}
	if s.client.SendJSON(s.ctx, "Page.getFrameTree", map[string]any{}, sid, &tree) == nil {
		s.setMainFrame(sid, tree.FrameTree.Frame.ID)
	}

	s.client.On("Network.requestWillBeSent", func(params json.RawMessage, s2 string) {
		if s2 != sid {
			return
		}
		var p struct {
			RequestID string `json:"requestId"`
			Type      string `json:"type"`
			FrameID   string `json:"frameId"`
			Request   struct {
				URL string `json:"url"`
			} `json:"request"`
		}
		if json.Unmarshal(params, &p) == nil && !subframeRequest(p.FrameID, s.mainFrameOf(sid)) {
			s.startReq(sid, p.RequestID, p.Request.URL)
		}
	})
	done := func(params json.RawMessage, s2 string) {
		if s2 != sid {
			return
		}
		var p struct {
			RequestID string `json:"requestId"`
		}
		if json.Unmarshal(params, &p) == nil {
			s.doneReq(sid, p.RequestID)
		}
	}
	s.client.On("Network.loadingFinished", done)
	s.client.On("Network.loadingFailed", done)
	s.client.On("Page.frameNavigated", func(params json.RawMessage, s2 string) {
		if s2 != sid {
			return
		}
		var p struct {
			Frame struct {
				ID       string `json:"id"`
				ParentID string `json:"parentId"`
			} `json:"frame"`
		}
		// A new document of the main frame (a pushState is not a
		// frameNavigated, so a SPA route change keeps its requests).
		if json.Unmarshal(params, &p) == nil && p.Frame.ParentID == "" {
			s.resetReqs(sid)
			s.setMainFrame(sid, p.Frame.ID)
		}
	})

	s.client.On("Page.javascriptDialogOpening", func(params json.RawMessage, s2 string) {
		if s2 != sid {
			return
		}
		// It must be asynchronous: the handler runs on the read loop and
		// handleDialog does a Send (which waits for a response from the loop
		// itself).
		go s.handleDialog(sid, params)
	})
	return nil
}

func (s *Session) remove(targetID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.tabs, targetID)
	for i, id := range s.order {
		if id == targetID {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
	if s.active == targetID {
		s.active = ""
		if len(s.order) > 0 {
			s.active = s.order[0]
		}
	}
}

func (s *Session) removeBySession(sessionID string) {
	s.mu.Lock()
	targetID := ""
	for id, tab := range s.tabs {
		if tab.SessionID == sessionID {
			targetID = id
			break
		}
	}
	s.mu.Unlock()
	if targetID != "" {
		s.remove(targetID)
	}
}

// Tabs lists the tabs in the order they appeared.
func (s *Session) Tabs() []TabInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]TabInfo, 0, len(s.order))
	for i, id := range s.order {
		tab, ok := s.tabs[id]
		if !ok {
			continue
		}
		out = append(out, TabInfo{
			Index:    i + 1,
			TargetID: id,
			Active:   id == s.active,
			Title:    tab.Title,
			URL:      tab.URL,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Index < out[j].Index })
	return out
}

// activeTab returns the active tab without waiting for attachment.
func (s *Session) activeTab() (*Tab, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.active
	if id == "" {
		if _, ok := s.tabs[s.prefActive]; ok {
			id = s.prefActive
		}
	}
	if id == "" && len(s.order) > 0 {
		id = s.order[0]
	}
	s.active = id
	tab := s.tabs[id]
	if tab == nil {
		return nil, fmt.Errorf("no tab open")
	}
	return tab, nil
}

// attachIfNeeded attaches the tab if it is not attached yet.
func (s *Session) attachIfNeeded(tab *Tab) {
	s.mu.Lock()
	need := tab.SessionID == ""
	targetID, url, title := tab.TargetID, tab.URL, tab.Title
	s.mu.Unlock()
	if need {
		s.attachTarget(targetID, url, title)
	}
}

// TabIndex returns the 1-based index of a tab (its `tab <n>` ref).
func (s *Session) TabIndex(targetID string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, id := range s.order {
		if id == targetID {
			return i + 1, true
		}
	}
	return 0, false
}

// Active returns the active tab already ready, attaching only it if needed.
func (s *Session) Active() (*Tab, error) {
	tab, err := s.activeTab()
	if err != nil {
		return nil, err
	}
	s.attachIfNeeded(tab)
	<-tab.ready
	if tab.initErr != nil {
		return nil, tab.initErr
	}
	return tab, nil
}

// ActiveSID returns the sessionId of the active tab.
func (s *Session) ActiveSID() (string, error) {
	tab, err := s.Active()
	if err != nil {
		return "", err
	}
	return tab.SessionID, nil
}

// Find locates a tab by targetId or by 1-based index.
func (s *Session) Find(ref string) (*Tab, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range s.order {
		if id == ref {
			return s.tabs[id], nil
		}
	}
	var index int
	if _, err := fmt.Sscanf(ref, "%d", &index); err == nil && index >= 1 && index <= len(s.order) {
		return s.tabs[s.order[index-1]], nil
	}
	return nil, fmt.Errorf("tab %q does not exist (use `axscope tabs`)", ref)
}

// Select switches the active tab; `activate` also brings the window forward.
// By default it does not, so it does not steal focus on every command.
func (s *Session) Select(ctx context.Context, ref string, activate bool) (*Tab, error) {
	tab, err := s.Find(ref)
	if err != nil {
		return nil, err
	}
	if activate {
		if _, err := s.client.Send(ctx, "Target.activateTarget",
			map[string]any{"targetId": tab.TargetID}, ""); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	s.active = tab.TargetID
	s.mu.Unlock()
	s.saveActive()
	s.attachIfNeeded(tab)
	<-tab.ready
	if tab.initErr != nil {
		return nil, tab.initErr
	}
	return tab, nil
}

// Ready finds a tab by ref and attaches it if needed, without making it the
// active one.
func (s *Session) Ready(ref string) (*Tab, error) {
	tab, err := s.Find(ref)
	if err != nil {
		return nil, err
	}
	s.attachIfNeeded(tab)
	<-tab.ready
	if tab.initErr != nil {
		return nil, tab.initErr
	}
	return tab, nil
}
