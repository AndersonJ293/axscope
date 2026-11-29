package agent

import (
	"context"
	"fmt"
	"time"

	"github.com/AndersonJ293/axscope/internal/browser"
	"github.com/AndersonJ293/axscope/internal/command"
	"github.com/AndersonJ293/axscope/internal/protocol"
)

// handler is the single command signature; sess is nil for commands that need
// no browser.
type handler func(ctx context.Context, sess *browser.Session, req protocol.Request) protocol.Response

// route says how a command is served and whether it requires a live browser.
type route struct {
	needsSession bool
	handle       handler
}

// routes is the command → handler registry, the only place tying a command name
// to its behavior; command.Specs stays the source of truth for what exists (CLI,
// help and MCP derive from it).
func (a *Agent) routes() map[string]route {
	return map[string]route{
		"ping":   {handle: a.ping},
		"status": {handle: a.status},
		"help":   {handle: a.help},
		"script": {handle: a.runScript},
		"batch":  {handle: a.batch},

		"open":     {needsSession: true, handle: a.open},
		"snap":     {needsSession: true, handle: a.snap},
		"click":    {needsSession: true, handle: a.clickLike},
		"hover":    {needsSession: true, handle: a.clickLike},
		"drag":     {needsSession: true, handle: a.drag},
		"download": {needsSession: true, handle: a.download},
		"upload":   {needsSession: true, handle: a.upload},
		"fill":     {needsSession: true, handle: a.fillLike},
		"type":     {needsSession: true, handle: a.fillLike},
		"press":    {needsSession: true, handle: a.press},
		"dialog":   {needsSession: true, handle: a.dialog},
		"select":   {needsSession: true, handle: a.selectOption},
		"check":    {needsSession: true, handle: a.checkLike},
		"uncheck":  {needsSession: true, handle: a.checkLike},
		"scroll":   {needsSession: true, handle: a.scroll},
		"viewport": {needsSession: true, handle: a.viewport},
		"wait":     {needsSession: true, handle: a.wait},
		"waitgone": {needsSession: true, handle: a.wait},
		"read":     {needsSession: true, handle: a.read},
		"find":     {needsSession: true, handle: a.find},
		"eval":     {needsSession: true, handle: a.eval},
		"tabs":     {needsSession: true, handle: a.tabs},
		"tab":      {needsSession: true, handle: a.switchTab},
		"newtab":   {needsSession: true, handle: a.newTab},
		"closetab": {needsSession: true, handle: a.closeTab},
		"back":     {needsSession: true, handle: a.history},
		"forward":  {needsSession: true, handle: a.history},
		"reload":   {needsSession: true, handle: a.reload},
		"console":  {needsSession: true, handle: a.console},
		"net":      {needsSession: true, handle: a.net},
		"shot":     {needsSession: true, handle: a.shot},
		"record":   {needsSession: true, handle: a.record},
	}
}

// dispatch runs the request. ping/status/script never bring up a browser; every
// other command ensures the session first — including an unknown one, which is
// refused only after the session exists.
func (a *Agent) dispatch(ctx context.Context, req protocol.Request) protocol.Response {
	a.mu.Lock()
	a.note = ""
	// batch and script only carry their steps; the steps are the commands.
	if req.Cmd != "batch" && req.Cmd != "script" {
		a.prevStart, a.curStart = a.curStart, time.Now()
		a.cmd = req.Cmd
	}
	a.mu.Unlock()
	r, found := a.routes()[req.Cmd]
	if found && !r.needsSession {
		return r.handle(ctx, nil, req)
	}
	sess, err := a.ensure(ctx)
	if err != nil {
		return protocol.Fail(sessionError(err))
	}
	if !found {
		return protocol.Fail(fmt.Errorf("command %q is not handled by the daemon", req.Cmd))
	}
	a.mu.Lock()
	a.before = nil
	a.mu.Unlock()
	if summaryCommands[req.Cmd] {
		if sid, err := sess.ActiveSID(); err == nil {
			st := a.readState(ctx, sess, sid)
			a.mu.Lock()
			a.before = st
			a.mu.Unlock()
		}
	}
	return r.handle(ctx, sess, req)
}

func (a *Agent) ping(_ context.Context, _ *browser.Session, _ protocol.Request) protocol.Response {
	return ok("pong")
}

// help answers the command catalog. It is exposed over MCP so a client can list
// what exists before guessing tool names (or reaching for `eval`), and it needs
// no browser.
func (a *Agent) help(_ context.Context, _ *browser.Session, _ protocol.Request) protocol.Response {
	return ok(command.Help())
}

// sessionError adds the way out when the session could not be brought up, so a
// dropped browser connection does not read as a dead end: the next command
// rebuilds the session, and `status` names the state.
func sessionError(err error) error {
	return fmt.Errorf("%w — the session could not be brought up; run `axscope status` for its state (the next command retries)", err)
}
