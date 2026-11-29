# axscope

**Agent-driven browser:** it reads the screen as text, acts by identity, and
renders a cursor — for the agent and for whoever is watching.

One binary, four roles:

```bash
axscope <command>   # client: talks to the daemon (starting it if needed)
axscope serve       # the daemon (live browser, unix socket)
axscope mcp         # MCP server over stdio, pointing at the same daemon
axscope install     # downloads Chrome for Testing
```

## Principles

1. **Read the screen as text** (`snap`) — an accessibility tree with stable
   `ref`s, never raw HTML or pixels.
2. **Act by identity** (`click e12`, `css=...`, `text=...`) — a coordinate is
   never the first option.
3. **Converge, don't sleep** (`wait`/`waitgone`, `Settle`) — fail loudly when
   the page will not settle instead of masking it with `sleep`.
4. **Batch** (`batch`, `script`) — N steps in one call, no round trip per step.
5. **See** — cursor, halo, target spotlight and a tab HUD injected into the page.

## Why raw CDP (and not Playwright)

Playwright is a _testing_ framework: it wants to own the browser lifecycle,
boots its own Chromium with a clean profile (losing your logins) and hides the
protocol — the `ref` snapshot it uses in its MCP is an internal API
(`_snapshotForAI`).

CDP hands over exactly what matters:

| Need | Where it comes from |
|---|---|
| Native tabs | `Target.*` |
| The screen as text | `Accessibility.getFullAXTree` |
| Cursor at an exact coordinate | `Input.dispatchMouseEvent` |
| An overlay that survives navigation | `Page.addScriptToEvaluateOnNewDocument` |

And Node is not a dependency: the CDP client is Go + `WebSocket`.

## Install

```bash
make install                       # → ~/.local/bin/axscope
axscope install --engine all       # Chrome for Testing + chrome-headless-shell
axscope engines                    # what is available
```

If `~/.local/bin` is not on your `PATH`, use `PREFIX=/usr/local/bin make install`.

The binaries live in `~/.local/share/axscope/browsers/`. The profile lives in
`~/.local/share/axscope/profiles/<session>/` — it is persistent, so logins
survive across runs.

`--engine` accepts `chrome` (default), `shell` (chrome-headless-shell) or `all`.

### MCP in opencode

```json
{
  "mcp": {
    "axscope": {
      "type": "local",
      "command": ["/home/USER/.local/bin/axscope", "mcp"]
    }
  }
}
```

The MCP exposes **8 tools**: `batch`, `snap`, `open`, `click`, `fill`, `wait`,
`shot` and `help`. Every other command — `type`, `press`, `select`, `check`,
`scroll`, `read`, `find`, `eval`, the tabs, the history — runs as a **step of
`batch`**, and `batch`'s description carries their grammar (derived from the
command table), so an agent knows they exist without a call to `help`:

```
batch steps=["type css=#q bra", "press Enter", "wait --change within=css=#results"]
```

Why so few: every schema is sent on every request, clients cap the tool count
across all servers (Cursor at 40 — axscope alone used to take 34 of them), and
a client that loads tools on demand pays a round trip per tool. The catalog is
4 KB instead of 7 KB, and a batch step costs nothing until it is used.
`AXSCOPE_MCP_TOOLS=all` exposes one tool per command instead (38). The server
says all this in the `instructions` of the `initialize` handshake, so a client
that sees 8 tools knows the rest is a batch step away.

A tool call runs in its own goroutine and is capped by
`AXSCOPE_MCP_TIMEOUT_MINUTES` (default `10`, `0` = no cap). A client
`notifications/cancelled` stops the call in flight, and the daemon stops the
command when the connection closes: a slow `wait` blocks neither `ping` nor the
next call, and a command that never returns cannot hold the session forever.

**A server does not outlive its client.** It exits on stdin EOF, on SIGTERM
(which it used to swallow while blocked reading stdin), and — for a client that
reconnects and abandons the old server with its stdin still open — when its
client process is gone, or when a newer axscope server of the same client took
over and this one sat idle for 10 minutes with nothing in flight. A busy server
is never cut, so a client that runs two on purpose keeps both.

**Each MCP server gets its own session** (e.g. `opencode-a1b2`), so two opencode
instances do not see each other's tabs or refs. The CLI keeps `default`, so it no
longer shares the browser with the MCP by accident: run `axscope sessions` to see
the live ones and attach with `AXSCOPE_SESSION=<id> axscope …`. Set
`AXSCOPE_SESSION` in the MCP environment (or in both) to join an explicit
session on purpose — the shared mode, also useful to survive a client restart.
`status` names the session either way. An auto session is **stopped when its MCP
server exits** (and, as a safety net for a killed client, after 30 idle minutes),
so it does not leave an orphan browser behind; `AXSCOPE_IDLE_MINUTES=0` disables
the idle window, and an explicit session is never stopped automatically.

## Usage

```bash
axscope open https://example.com     # navigates (or uses the active tab)
axscope snap                         # reads the screen
axscope snap within=css=#results     # reads only that element (ref, css= or text=)
axscope snap depth=2                 # the outline: cut containers keep a ref to open
axscope snap --viewport              # only what is inside the window
axscope snap --delta                 # only what changed since the last snap
axscope click e1                     # acts by the ref from the last snap
axscope fill e5 "owner@example.com"
axscope press Enter
axscope wait "Dashboard"             # converges, doesn't sleep
axscope wait "Ready" within=css=#list   # the text, but only inside the container
axscope wait "Saved|Error"           # whichever comes first (a timeout lists the headings it saw)
axscope wait css=#submit --enabled   # waits for the state, not the text
axscope wait url=settings/rules      # waits for the URL (a SPA changes it with no new text)
axscope wait --network-idle          # waits until the requests stop (requests open > 5 s, like reCAPTCHA, do not count)
axscope wait --change within=css=#lb # waits for the region to change and settle, then reads it with refs
axscope find css=#submit             # the ref the last snap gave a css=/text= target, without acting
axscope download e7                  # saves the file a target offers, returns its path
axscope read --links                 # the links of the page as `label — href` (absolute)
axscope read --links match=job/       # only the links whose label or URL has it ("A|B" for either)
axscope read "#results" --links --scroll   # a virtualized/infinite list: scrolls it and gathers every link
axscope read --table                 # an HTML <table> as aligned rows
axscope reload --hard                # reloads bypassing the cache — the remedy for a dead UI
axscope tabs                         # open tabs (the active one is marked *)
axscope status                       # session, engine, connection, CDP endpoint, live tabs, refs
axscope viewport 360x800 mobile=1    # emulates a phone (metrics + touch); --reset restores
axscope shot /tmp/evidence.png       # capture (with cursor and spotlight)
axscope record start                 # video of the active tab (tab=2 for another; needs ffmpeg)
axscope record stop /tmp/demo.mp4    # each tab records on its own, whatever is in front
axscope script scenario.txt          # the same, one command per line from a file
```

### Batch: the fast path

`batch` runs a list of commands in one call. Over MCP that is one round trip
instead of N, and the answer says how far it got:

```
batch steps=["fill css=#username tomsmith", "fill css=#password s3cret",
             {"cmd":"click","target":"css=button[type=submit]"},
             "wait \"You logged into\""] snap=final

[1/4 106ms] > fill css=#username tomsmith
ok: fill css=#username = "tomsmith"
url: https://the-internet.herokuapp.com/login
[2/4 85ms] > fill css=#password s3cret
ok: fill css=#password = "s3cret"
[3/4 873ms] > click target=css=button[type=submit]
ok: click css=button[type=submit]
url: https://the-internet.herokuapp.com/secure
[4/4 1ms] > wait "You logged into"
ok: "You logged into" appeared in 1ms — at div.row — …
-- 4/4 ok in 1.1s

title: The Internet
…
```

- A step is a command line (`"click e3"`) or an object (`{"cmd":"fill",
  "target":"e5","value":"x"}`); an object's argument names are checked, so a typo
  is refused instead of ignored.
- It stops at the first error (`-- stopped at step 3/4 (1 not run)`); `--continue`
  runs the rest anyway.
- `snap=final` reads the screen after the last step — act and look in one call.
- A `url:` line appears only when the step changed the URL.
- From the CLI, `steps` is the same list as JSON text: `axscope batch '["press Tab","press Enter"]'`.

When an MCP client drives the page one action per call, the answer eventually
carries a tip pointing at `batch` (after three actions in a row, then sparingly).

`open` and `newtab` name the tab they landed on (`tab: [2] <targetId>`), so you do
not need a `tabs` round trip to know where you are.

A target accepts four forms: `e12` (ref), `css=.button`, `text=Sign in` and
`pos=x,y` (the element under the point — and **the action happens at the
point**, not at its center, which is what lets you click inside an iframe). Open
shadow roots are traversed: the accessibility tree flattens them — the snapshot
shows what is inside, with a ref — and aiming by `text=`/`css=` reaches in too.

When a `text=` or `css=` target matches several elements the search cannot tell
apart, the action still happens on the first one — and says so, with the way to
pick another:

```
$ axscope click "text=Launch demo modal"
ok: click text=Launch demo modal
note: 5 elements match text=Launch demo modal — acted on the first; pick another with `text=Launch demo modal >> nth=1` (0-based) or a ref from snap
```

`>> nth=N` is Playwright's syntax and 0-based. For `text=` it indexes the
matches tied at the best preference (exact name, in view, uncovered), counted
once per target (the `<span>` inside a `<button>` is the same target); for `css=`
it indexes `querySelectorAll`.

**Cross-origin iframes** (a payment form, an embedded widget) are read too: the
frame runs in another process, so axscope reads its tree through a CDP session
of the frame's own and grafts it on the `<iframe>` line, refs included. Such a
ref works like any other: every action (`select`, `drag`, `upload` and
`download` too), `scroll target=`, `wait --enabled`, `find`, `wait within=` and
`snap within=` — the element is measured in the frame and the input lands at its
point in the page. A `css=`/`text=` target the page lacks is looked for inside
the frames the last `snap` reached, so an item with no ref can still be dragged.
A `drag` has both ends in one document: from the page into a frame it is
refused. It works
through the browser extension too (0.1.5+: reload it after updating), which
auto-attaches each cross-origin frame of its tabs as a child debugger session.

`snap` prints each ref with the reading's generation (`e12#7`), because an old
ref can point at whatever now occupies that position. You do not have to repeat
it: a plain `e12` means the **current** reading, and an explicit older
generation (`e12#3` after a new `snap`) is refused with the current one named.

In a long form the tree changes on every step, so the reading moves under the
refs (`#4`, `#5`, …). Aim by `css=`/`text=` there — or `find` to see the ref the
current reading gives them — because those forms are resolved in the reading of
the moment; a ref only pays off while the page holds still.

An action's answer also says what it did beyond `ok`, and only when something
changed, since every line is context:

```
ok: click css=#apply
url: https://example.com/jobs
dialog opened: "Apply to Example"
```

`dialog opened: "…"` / `dialog closed: "…"`, `new tab: [2] <url> (now the active
tab)` and `title: "A" → "B"`; an action that changed none of them adds nothing.

When the target refuses the action, the action **is not sent** and the response
says why and what to do next: the target is disabled (`wait --enabled`), the
target is covered (`to click the point anyway, use pos=x,y`), or the target is
outside the window of the container that clips it. Clicking a covered button
answers `ok` and does nothing — and still lands on the top layer, with whatever
side effect the page gives it. Text that did not make it into the field
(`the field is still empty`) and a click that was sent but the target never saw
are also not silently ignored.

A page that ignores synthetic pointer events (`pointer-events: none`, a handler
that only trusts a programmatic click) is the case for `click --dom`, which
resolves the same target but fires `element.click()` on the node:

```
$ axscope click text=Fire
error: click on text=Fire: the target has pointer-events: none — the pointer cannot reach it
$ axscope click text=Fire --dom
ok: click text=Fire (dom)
```

The default stays the real pointer: `--dom` has no pointer geometry and no
hit-testing, so it can fire on something the user could not reach.

`select` chooses an option in a native `<select>` **or** a standard ARIA
combobox/listbox, by the option's visible label; it clicks the `role=option` with
the real pointer and then checks the choice committed. A widget that highlights
the option without selecting it is reported, not answered with a bare `ok`:

```
$ axscope select css=#checks "CI / test"
ok: select css=#checks = CI / test (the selection did not commit — the option was highlighted but not selected (a custom combobox? try `type` then `press Enter`, or `eval`))
```

For a widget outside the standard pattern, `type` + `press Enter` or `eval` is the
escape hatch.

A page with unsaved changes holds back an `open` with `beforeunload`; the refusal
names that and the way out instead of a raw `net::ERR_ABORTED`:

```
$ axscope open https://example.com/next
error: the page has unsaved changes and blocked the navigation — leave it with `open --force`
$ axscope open https://example.com/next --force
ok: https://example.com/next
```

### Waiting for what a filter loads

A search box that asks the backend (a country picker, a job form's city field)
has no text to wait for: you do not know the options until they arrive.
`wait --change` waits for the page — or the `within=` region — to change and
settle, then answers with a reading of it:

```
$ axscope type css=#q b
$ axscope wait --change within=css=#lb
ok: changed in css=#lb after 1487ms, settled at 2132ms

-- scope: listbox
- listbox [ref=e1#1]
  - option "Brasil" [ref=e2#1]
  - option "Bolívia" [ref=e3#1]
  - option "Bélgica" [ref=e4#1]
  - option "Bulgária" [ref=e5#1]
$ axscope click e2
```

Settled means the DOM held still for 300 ms, no request was in flight, the DOM
still held after that, and nothing inside says `aria-busy`, so a debounced
search that shows "Loading…" before its fetch is not read too early. The region
may not exist yet (a listbox that opens on typing): it is waited for, and its
appearing counts as the change. A change the previous step already caused
counts too — a list that opened during the `click`, a filter applied during the
`type` — from a log of the page's DOM changes that axscope keeps (`ok: changed
in css=#lb during the previous step (206ms into it)`); then only the settling is
waited for. Attribute churn from animations (`class`,
`style`) does not count. The default timeout is 10 s (`wait --change 3000`);
"nothing changed" is an error, and a region that never holds still is read as
it is, with a note.

### Reading part of the page

A long page costs context on every `snap`. Three ways to read less:

- `snap within=<target>` reads one element — a ref, `css=` or `text=` — with the
  element as the top line. A plain `<div>` the tree drops works too (the header
  names it `div.results`). It does not scroll the page.
- `snap depth=N` cuts the reading at N levels. Each cut container stays as one
  line with a ref and what it holds, so the outline is also the map:

  ```
  - table
    - row [ref=e12#6] (4 targets inside)
  $ axscope snap within=e12
  ```

- `snap --viewport` leaves out what is wholly off screen and says how much
  (`-- viewport only: 199 targets off screen left out`).

On the Bootstrap modal docs page (16 878 px tall) the full reading is 39 KB,
`depth=2` 17 KB and `--viewport` 9 KB.

**Only what changed.** `snap --delta` compares with the tab's previous reading
(same page, same options) and prints the changed lines with one line of context:

```
-- delta vs #1: +2 -3 lines; unchanged lines keep their refs
  - form
-   - checkbox [ref=e2#1]
-   - text: A checkbox
-   - button "Remove" [ref=e3#1]
+   - button "Add" [ref=e3#2]
+   - paragraph: It's gone!
  - separator
```

That works because **refs are stable across readings of the same page**: an
element keeps its number (`e3` above is the same button, now labelled "Add"), and
a new element gets a number above every earlier one, so a plain `e12` never
silently moves to another element. A page that changed almost entirely, or no
earlier reading, gives the full reading with a note.

**A reading has a ceiling.** Past 24 KB (`AXSCOPE_SNAP_MAX_BYTES`, `0` = off) the
answer keeps the start, cut at a line, and saves the whole reading to a file:
`-- cut at 805 of 1504 lines (38 KB); the whole reading is in /tmp/axscope-snap-….txt — or narrow it: within=<target>, depth=2, --viewport`.

**What would be noise is summarized.** A closed `<select>` with more than 10
options is one line — `combobox "Phone country code" [collapsed] value="Brazil
(+55)" (250 options — \`select e1 "<label>"\` picks one)` — since `select` picks by
label (in a real application dialog those options were ~250 of 285 lines); open, it
lists them all. A virtualized list's placeholder rows become
`- (18 empty items — not rendered yet; scroll to load them)`, and `depth=` cuts
containers, never a button whose only content is its label.

**An open modal is read alone.** When a dialog is modal (`aria-modal=true` or
`<dialog>.showModal()`), the page behind it cannot be used, so `snap` reads the
dialog and says so:

```
-- 6 lines, 4 refs
-- scope: dialog "Modal title" — an open modal; the page behind it is left out (--page reads it all)
- dialog "Modal title" [ref=e1#1]
  - heading "Modal title" [level=1]
  - button "Close" [ref=e2#1]
  - paragraph: Woo-hoo, you're reading this text in a modal!
  - button "Close" [ref=e3#1]
  - button "Save changes" [ref=e4#1]
```

Before, the same `snap` was 250 refs of the page with the dialog's three buttons
somewhere in the middle. A closed (hidden) modal and a non-modal dialog (a chat
widget) do not scope the reading; `--page` turns the scope off.

The snapshot header says where you are, including inside a scrollable area:

```
-- 261 lines, 57 refs · scroll: page 2075/2844 · #virtual 5000/41672
```

The accessibility tree does not carry scrolling, so this comes from the DOM. The
largest areas come first, and the short selector (`#id`, `tag.class`) works
directly with `css=`. When an area also scrolls sideways, the header adds that
axis (`#code 5000/41672 x120/800`); without it the format stays as above.

`scroll` moves the scroller under the middle of the screen. When it cannot move —
the page is already at its end — it falls back to the largest scrollable area in
view and the answer names whichever moved (`#jobs 400/1914`); `target=` picks the
container yourself.

`viewport <width>x<height>` emulates a device — `viewport 360x800 mobile=1` is a
phone (the metrics plus touch), `scale=2` sets the device pixel ratio, and
`--reset` (or `viewport reset`) returns to the real window. `snap` and `shot`
follow it, so a responsive layout is checked without resizing the window. In
`mobile=1` a page that carries a viewport meta lays out at the device width, which
is the normal case; without one it falls back to the 980px mobile default.

The end of the snapshot lists the **clickables the tree does not mark** — a `div`
with a handler and `cursor: pointer`, the case of the chat that never becomes a
target:

```
-- clickables without a role in the tree (the snapshot does not mark them; here is the selector):
  div[data-id="ana"] — "Ana Souza — Hi Ana! I'm interested"
```

The criterion is deliberately narrow: only a container **with no target inside**.
A card that wraps buttons already has targets, and listing it would be noise —
the same page produced 249 candidates by raw `cursor: pointer` against 3 by this
criterion. The selector is checked against the page itself and prefers the data
attribute over the class: a state class (`active`) changes, and a selector that
carries it breaks on its own.

### Patterns that save calls

What agents on real listing and search pages kept rediscovering:

- **Check the browser first.** `status` says `connection: ok` and the engine
  before a long run. Through the extension, a browser with no extension
  connected fails the first command; knowing that up front beats finding it
  mid-task.
- **A filter often lives in the URL.** Many SPAs keep their search state in
  the query string (`?q=…&page=2`, sometimes a JSON blob). Set a filter once in
  the UI, read the URL, and `open` variations of it: one call instead of a
  form per search, and a page number becomes a parameter.
- **Exact wording is a guess.** `wait "About the job|Job description"` takes
  whichever section title the page uses; a text that never came is answered
  with the headings the page does have.
- **A long or virtualized list:** `read --links --scroll match=<path>` scrolls
  it and gathers every item link, then `read <selector>` or `open` each one.
- **A JS-rendered board with no text to wait for:** `wait --network-idle`, or
  `wait --change within=<list>` after the action that loads it.
- **Read-only extraction** that no command covers is `eval` with a function:
  `eval () => [...document.querySelectorAll('time')].map(t => t.dateTime)`.

### Keys and evidence

`press` sends a key or a shortcut to whatever has focus. The named keys are
`Enter`, `Tab`, `Escape`/`Esc`, `Backspace`, `Delete`, the arrows (`ArrowUp`,
`ArrowDown`, `ArrowLeft`, `ArrowRight`), `Home`, `End`, `PageUp`, `PageDown`,
`Space` and `F1`–`F12`; any single printable character is sent as itself.
Modifiers combine with `+`: `Control`/`Ctrl`, `Alt`, `Shift` and
`Meta`/`Cmd`/`Command`/`Super`.

```bash
axscope press Enter
axscope press Control+A
axscope press Shift+Tab
axscope press Escape            # closes a menu or a modal — the usual way out
```

`shot` captures a PNG and **returns the path it wrote**. Without a path it goes to
a temporary file (`/tmp/axscope-*.png`); with one, it writes exactly there, with
the cursor and the spotlight. `--full` captures the whole page, beyond the
viewport. The path is on the machine running the daemon, so it goes straight into
an evidence attachment:

```bash
axscope shot /tmp/evidence.png
axscope shot /tmp/evidence.png --full
gh issue comment 42 --body "screenshot of the failure" --attach /tmp/evidence.png
```

### Filling rich text

`fill` delivers the text with `Input.insertText`, so on a `contenteditable` a `\n`
starts a new block and `\n\n` leaves an empty one (the first line is a bare text
node, the rest become `<div>`s):

```
$ axscope fill css=#note $'first\nsecond\n\nfourth'
$ axscope eval 'document.getElementById("note").innerHTML'
first<div>second</div><div><br></div><div>fourth</div>
```

On an `<input>`/`<textarea>` the same `\n` stays a line break in the value. A line
that starts with `-` or `•` is **not** a real list — the editor keeps it as a
paragraph with the bullet as text (`- alpha<div>- beta</div>`), which is what
ProseMirror (LinkedIn) does with pasted text. When a real `<ul>`/`<li>` matters,
insert it with `eval`, replacing the selection:

```bash
axscope eval '(function(){const ce=document.getElementById("note");ce.focus();const r=document.createRange();r.selectNodeContents(ce);const s=getSelection();s.removeAllRanges();s.addRange(r);document.execCommand("insertHTML",false,"<ul><li>alpha</li><li>beta</li></ul>");return ce.innerHTML;})()'
```

`type` types character by character — it fires the keyboard handlers — and a `\n`
there is sent as `Enter`, so the editor breaks the block the same way.

### Scripts

One step per line, `#` comments, quotes for spaces:

```
# scenario: sign in to the dashboard
open https://example.com/login
snap
fill e1 "owner@example.com"
fill e2 "password"
click e3
wait "Dashboard"
snap
shot /tmp/dashboard.png
```

## Modes: which browser

The engine is a property of the **session**: the daemon starts the browser with
the chosen engine on the first call. Changing the engine on a live session
requires `stop` (or use another session). `axscope engines` shows what is
installed.

| Mode | Engine | RAM (1 tab) | Sees the screen? |
|---|---|---|---|
| **(default) extension** | your Brave, already logged in | — (already open) | ✅ tabs + cursor |
| **`--chrome`** | Chrome for Testing | ~1850 MB | ✅ tabs + cursor |
| **`--headless`** | chrome-headless-shell | ~505 MB | ❌ |

```bash
# default: your Brave, through the extension (the everyday mode)
axscope open https://example.com

# dedicated Chrome, when you want a separate browser
axscope --chrome open https://example.com

# no window at all, for batch work
axscope --headless script script.txt

# which sessions are alive, and how to attach to one
axscope sessions

# stop everything (all modes and their browsers)
axscope stop --all
```

Each mode is a **separate session** (`ext`, `chrome`, `headless`), so they
coexist: you can leave a script running windowless while you watch something
else in Brave.

The light mode is **not** a stripped-down Chromium: it is the same engine with
the same CDP, the same accessibility tree, the same real geometry and the same
coordinate click. There is just no window — so no drawn cursor.

Attaching still works for any Chromium already open with
`--remote-debugging-port=PORT` (`AXSCOPE_ATTACH=host:port`), letting you use your
everyday browser with your logins.

`axscope status` names the endpoint the session is using (`ws://…`), so falling
back to raw CDP does not mean reconstructing it; in extension mode it says there
is none, because the CDP runs inside your browser through the extension.

## The engine: what the research proved

The question "is there a lighter browser?" has a measured answer, not an opinion.

| Engine | Renders? | CDP | Verdict |
|---|---|---|---|
| **Chrome for Testing** | yes | complete | default of the **chrome** mode |
| **chrome-headless-shell** | yes (no window) | complete | **headless** mode: same engine, ~3.7x less RAM |
| Thorium / Helium / ungoogled / Cromite | yes | complete | the same Chromium with a patch; not smaller |
| Servo / WebKitGTK / QtWebEngine | yes | no (WebDriver) | loses CDP |
| **Lightpanda** | **no** (no rendering engine) | partial | see below |

### Lightpanda, measured

Probe in `cmd/cdpprobe` against `lightpanda serve`:

```
Browser.getVersion                 OK
Target.getTargets                  OK    0 targets   ← does not use the target model
Target.createTarget                OK    FID-0000000001
Accessibility.getFullAXTree        OK    (real tree, with role/name)
Runtime.evaluate                   OK    document.title = "Example Domain"
DOM.getDocument                    OK
Page.captureScreenshot             OK    (PNG of textual rendering)
DOM.resolveNode                    OK    => refs work
Accessibility (2 connections)      OK    two independent pages
geometry: <a> getBoundingClientRect  {width:5, height:5}  ← not real layout
```

Conclusions (corrected by measurement, not assumption):

- **Tabs: yes.** Each connection is an independent session, with its own page,
  cookies and memory — it is its `session_new` and the "MultiClient" from the
  blog. Not tabs in a visible bar, but independent, manageable pages.
- **Cursor: no, and it cannot.** The screenshot doc is explicit: *"the text
  layout Lightpanda computes, not a pixel-accurate browser rendering (no images,
  fonts or CSS colours)"*. With no faithful pixel, a drawn mouse is decoration.
- **Action by coordinate: no.** The `<a>` measured 5×5 — there is no real layout.
  That is why all of its click tools go by `selector`/`backendNodeId`. Our click
  (center + `Input.dispatchMouseEvent`) does not apply; it would mean firing an
  event on the node instead.
- **AX + refs: works.** 15 nodes, 11 with `backendNodeId`, and `DOM.resolveNode`
  OK.
- **Memory is the real gain**: 36 MB against ~505 MB for the headless shell. Even
  so, the headless shell delivers everything (geometry, coordinate click, faithful
  screenshot) — except the window.

Recommended use of Lightpanda: its native MCP, for crawl/extraction at scale. Not
as a visual engine.

## Extension mode: your own browser

Instead of starting a dedicated browser, the extension drives **your Brave** —
with the logins you already have. It is the most useful mode day to day.

```bash
axscope --ext open https://example.com
axscope --ext snap
axscope --ext click e3
```

### Why it needs an extension

Since Chrome/Chromium **136**, `--remote-debugging-port` is **ignored** when
using the default profile (a security measure so passwords and cookies are not
exposed). In other words: there is no debug-port path into your real profile. The
extension uses `chrome.debugger`, which works on the browser already open,
without restarting anything.

### Setup (once)

1. **Load the extension in Brave**
   `brave://extensions` → enable **Developer mode** → **Load unpacked** → point
   to `extension/` in this repository.

2. **Hide the debug banner** (optional, but recommended)
   The `chrome.debugger` API makes Chromium show a *"axscope started debugging
   this browser"* banner on every tab. To hide it:

   ```bash
   scripts/hide-debug-banner.sh install   # Brave/Chrome/Chromium, .desktop override, no sudo
   # close the browser completely and open it again
   scripts/hide-debug-banner.sh remove    # to revert
   ```

   It handles `brave`, `chrome` and `chromium` (all it finds, by default) and
   prints the `Exec` lines it changed. On **macOS and Windows** there is no
   `.desktop` to override: add `--silent-debugger-extension-api` to how you
   launch the browser yourself (Windows: the shortcut's target; macOS: a wrapper
   that runs the browser binary), or live with the banner.

3. Check the connection in the extension icon (it should say **connected**).

### How it works

```
extension (Brave)  ⇄  one connection per session  ⇄  daemon (Go)  ⇄  CLI / MCP
  chrome.debugger → real CDP on the tab
  chrome.tabs     → Target domain (tabs)
  chrome.tabGroups→ one group per session (the isolation)
```

Each session takes a port in the **8787–8802** range and gets its **own tab
group** in Brave. The extension only sees and only touches the tabs in that
session's group.

This solves three things at once:

- **several agents at the same time**, each with its own group, without
  fighting over a port;
- **each agent with as many tabs as it wants** inside its own group;
- **your personal tabs untouched** — and since it is the same profile, the
  agent's tabs are already logged in to your sites.

The extension synthesizes **only** the `Target` domain (tabs ↔ `chrome.tabs`) and
forwards everything else — `Accessibility`, `DOM`, `Input`, `Runtime`, `Page` —
to `chrome.debugger`. That is why the whole driver works unchanged: the
accessibility tree is the **real** one, the click is by coordinate and the cursor
is rendered just like in the other modes.

Each tab is attached **on demand** — only the one being used. Opening the agent
does not sweep or instrument your tabs.

### Distribution and permissions

The extension is installed **unpacked** (`brave://extensions` → Developer mode →
**Load unpacked**), not from the Chrome Web Store, and there is no plan to list
it:

- It asks for **`debugger`** (drives a tab through CDP), **`tabs`** and
  **`tabGroups`** (one group per session is the isolation), **`storage`** (which
  group a session owns) and **`downloads`** (saves a file without the browser's
  save dialog) — plus **`<all_urls>`**, because it has to reach whatever site you
  point it at. A store listing with that pair (`debugger` + `<all_urls>`) is
  impractical, and the permission is broad by design.
- The debug-banner workaround is a **`.desktop` override** on Linux, which a
  store package cannot install.
- Unpacked means you run the code in this repository: no third-party build
  between you and your browser.

What the permissions reach is bounded in [`SECURITY.md`](SECURITY.md): the
extension attaches only to the tabs inside the agent's group, only on demand, and
the daemon socket is readable only by the same user. A **store-friendly path**
(optional permissions requested on first use, or per-site host permissions) is a
possible follow-up, not a promise.

### Group name

The group appears as **`<Agent> <N> · <session>`** — `Opencode 1 · opencode-a1b2`,
`Claude 1 · work`. The number is assigned by the extension (the next free one for
that agent); the session is the id `axscope sessions` prints, so you can match a
group in the browser with the session you would attach to.

The agent name comes from the MCP configuration that is driving it:

```json
{
  "mcp": {
    "axscope": {
      "type": "local",
      "command": ["/home/USER/.local/bin/axscope", "mcp"],
      "environment": { "AXSCOPE_AGENT": "Opencode" }
    }
  }
}
```

Without that, the MCP tries the client name (`clientInfo.name`) and the CLI uses
`axscope`.

### Grant and revoke access: drag the tab

The group **is** the permission interface. There is no menu or configuration:

- **drag one of your tabs into an agent's group** → it can now see and drive it
  (useful for working on a tab where you are already logged in, with the state
  you already set up);
- **drag it out** → the access is revoked immediately, and the debugger is
  released from that tab too.

Tabs the agent opens itself are born inside its group.

## Cursor overlay

Injected on every navigation via `Page.addScriptToEvaluateOnNewDocument`. Cautions
that cost real bugs:

- **no `innerHTML`** — pages with Trusted Types would reject the assignment;
- **CSS via `adoptedStyleSheets`** — immune to `style-src`;
- **positioning via CSSOM** (`el.style.*`), not via a `style` attribute;
- **`aria-hidden`** on the host — otherwise the HUD shows up in `snap` itself;
- **`top: auto`** on the HUD — the base rule sets `top:0` and the box stretched.

The cursor glides from where it was to the target — 40 ms for a short hop, up to
80 ms for a long move — and the real input lands when it arrives; the click
tilts it around the tip and ripples. A navigation rebuilds the overlay, so the
cursor is put back where it was instead of vanishing until the next action.
`AXSCOPE_CURSOR_DELAY` (ms, default 80) caps the glide; `0` jumps with no wait.
`prefers-reduced-motion` jumps too.

## Disk

| Where | Size | What |
|---|---|---|
| `~/.local/share/axscope/browsers/` | ~650 MB | downloaded Chrome + headless shell |
| `~/.local/share/axscope/profiles/` | varies | profile (logins, state) |
| `~/.local/share/axscope/logs/` | ≤ 2 MB per session | daemon log, truncated on startup |

`axscope shot <file>` writes **exactly where you tell it**; without a path it goes
to a temporary file (`/tmp/axscope-*.png`). Nothing lands in the project, and the
tool only writes on its own what is necessary: profile, downloaded browsers (on
`install`) and the log (bounded).

```bash
axscope clean          # logs and dead sessions
axscope clean --all    # includes profiles and downloaded browsers
```

## Lifecycle

The daemon keeps the browser alive on purpose: the next call answers instantly
and the state (login, tabs) survives between commands. It does **not** hang
around forever if you ask it not to: `AXSCOPE_IDLE_MINUTES` shuts it down after N
idle minutes (default `0` = disabled, because a new Chrome start brings the
window to the front). An **MCP auto session** is the exception: it defaults to 30
idle minutes and is stopped when its MCP server exits, so an agent run does not
leave an orphan daemon behind.

To stop it right away, whenever you want:

```bash
axscope stop          # just the current session
axscope stop --all    # all sessions and all browsers
```

## Environment variables

| Variable | Effect |
|---|---|
| `AXSCOPE_SESSION` | session name (CLI default `default`; the MCP auto-provisions one; set it to share) |
| `AXSCOPE_ENGINE` | `ext`, `chrome` or `shell` (default `ext`) |
| `AXSCOPE_IDLE_MINUTES` | shuts the daemon down after N idle min (default 0 = off; an MCP auto session defaults to 30) |
| `AXSCOPE_HOME` | data directory |
| `AXSCOPE_CHROME` | Chromium executable |
| `AXSCOPE_ATTACH` | `host:port` of an already-open Chromium |
| `AXSCOPE_HEADLESS` | start without a window |
| `AXSCOPE_FORCE_AX` | `1` enables the accessibility tree when the browser starts (costs memory; the tree is normally enabled on demand) |
| `AXSCOPE_CURSOR_DELAY` | cap of the cursor glide before acting (ms, default 80; 0 = jump) |
| `AXSCOPE_SNAP_MAX_BYTES` | ceiling of one `snap` answer (bytes, default 24000; 0 = no ceiling) — the rest goes to a file |
| `AXSCOPE_AGENT` | agent name for the tab group |
| `AXSCOPE_BRIDGE_PORT` | first port for the extension bridge (default `8787`) |
| `AXSCOPE_MCP_TOOLS` | `all` exposes one MCP tool per command (default: 8 tools, the rest as `batch` steps) |
| `AXSCOPE_MCP_TIMEOUT_MINUTES` | bounds one MCP tool call (default 10; 0 = no bound) |
| `AXSCOPE_SPOTLIGHT` | `1` re-enables the target outline |
| `AXSCOPE_DEBUG` | `1` logs the best-effort presentation failures (daemon log) |

## Project layout

For an architectural overview, layer definitions and request flow, see
[`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md).

```
cmd/axscope/       entrypoint (client, serve, mcp, install)
cmd/cdpprobe/      CDP engine diagnostic probe
internal/cdp/      CDP client over WebSocket
internal/browser/  launcher, session/tabs, snapshot, actions, observation
internal/render/   overlay.inject.js + bridge (cursor, HUD, spotlight)
internal/agent/    command dispatcher
internal/command/  shared parser (CLI, script, MCP)
internal/daemon/   unix socket server
internal/mcpsrv/   MCP server (stdio, hand-rolled JSON-RPC)
internal/installer/ Chrome for Testing download
```

## Known limitations

- **Cross-origin iframe**: read and acted on (see *Cross-origin iframes*), but
  a `drag` cannot cross from the page into one, and `eval` runs in the page's
  document only.
- Native dialogs are dismissed by default; `dialog accept` arms the next one (a
  `confirm()` the flow has to say yes to), and the arming is consumed by that one
  dialog. A `beforeunload` keeps its own rule (`open --force`).
- `bootstrap` assumes the Chromium target model; alternative engines need their
  own path.
- **Reading and reaching are not the same set.** `snap` comes from the
  accessibility tree; aiming by `text=` walks the DOM. The two disagree in two
  measured cases:
  - **CSS-generated content** (`content: attr(...)`, typical of a tooltip) exists
    in the snapshot and **does not exist in the DOM** — and it enters the
    **name** of the surrounding element: a button went from `"Hover me"` to
    `"Hover me Tooltip loaded on hover"` after the hover. A target name is not
    stable; for logic that depends on it, use `ref`.
  - **Field label** is the reverse: `text=` now sees `placeholder` and an
    associated label to agree with what the snapshot shows, but a field **with no
    name at all** (no `aria-label`, label or placeholder) remains unreachable by
    identity — only by `ref` or `pos=`.
- `hover` enters from the outside on purpose: moving the pointer to where it
  already is does not fire `pointerenter`, and the action would answer `ok`
  without the page seeing anything.
- **`wait` and `text=` match by partial text — and the page usually repeats the
  word.** The response says where it found it (`in p.desc`), which is how you
  notice, and the way out is to wait for text that only exists on the target
  (`waitgone "Not yet"`).
- **A background tab is driven without stealing the tab you are on.** The session
  emulates focus (`Emulation.setFocusEmulationEnabled`), so `click` and `scroll`
  work on a tab the browser is not showing, and `document.hidden` reports false —
  which also lets `IntersectionObserver` advance an infinite feed or a lazy image.
  `axscope tab <n> --focus` stays for when you want to watch the tab.
- `upload` through `<input type=file>` sends the **path**, which the browser
  reads — valid for browser and daemon on the same machine (the extension case).
  In a dropzone the content travels as bytes, so the path does not matter.
- `download <target>` returns the path of the file the page offers. A link is
  fetched by the browser through the extension (`chrome.downloads`, no prompt), so
  the session's cookies apply; a button or a blob only exists in the page and goes
  through a real click. In extension mode the file lands in the browser's download
  folder — if the browser is set to **ask where to save each file**, an unattended
  run will prompt, so turn that setting off.
- Linux-first: the daemon uses a unix socket and the banner workaround is a
  `.desktop` override. macOS and Windows are not verified yet.

## Contributing

See [`CONTRIBUTING.md`](CONTRIBUTING.md) and
[`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md). Security issues: see
[`SECURITY.md`](SECURITY.md); pointing an LLM agent at untrusted pages: see
[`docs/USING_WITH_LLM.md`](docs/USING_WITH_LLM.md).

## License

[MIT](LICENSE).
