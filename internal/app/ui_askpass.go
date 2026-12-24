package app

import (
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
)

// passDialog is the askpass modal queue for git and ssh questions. Commands
// running on background workers call wait, which blocks until the user answers
// or cancels in the dialog, or the command is over. Answers live in memory only
// and are handed back through the askpass named pipe; they are never written to
// disk or a keychain.
//
// Concurrency: background workers only enqueue requests (mu) and park on
// req.reply. The dialog fields current/open/value/seq are owned by the UI
// thread, except for the handoff inside close and answer, which deliver
// through the buffered reply channel exactly once per request.
type passDialog struct {
	mu     sync.Mutex
	queue  []*passRequest
	closed bool

	// owner is the session of the tab the dialog belongs to, set once when
	// the tab's sync state is made: a question of a tab not on screen waits
	// in its queue, and the tab on screen learns about it from a toast.
	owner *session.Session

	current *passRequest // UI thread; guarded by mu during close
	open    bool         // UI thread
	value   string       // UI thread
	seq     int          // UI thread
}

type passRequest struct {
	prompt string
	reply  chan passReply
	over   <-chan struct{} // closed once the command that asks is over
}

// isOver reports whether nobody reads the answer any more.
func (r *passRequest) isOver() bool {
	select {
	case <-r.over:
		return true
	default:
		return false
	}
}

type passReply struct {
	answer string
	ok     bool
}

// passKind is what a prompt asks for.
type passKind int

const (
	askPassword passKind = iota
	askPassphrase
	askUsername
	askYesNo
)

var keyPrompt = regexp.MustCompile(`Enter\s+passphrase\s*for\s*(?:key\s*)?['"]([^'"]+)['"]`)

func kindOfPrompt(prompt string) passKind {
	lower := strings.ToLower(prompt)
	switch {
	case strings.Contains(lower, "passphrase"):
		return askPassphrase
	case strings.HasPrefix(lower, "username"):
		return askUsername
	case strings.Contains(lower, "(yes/no"):
		return askYesNo
	}
	return askPassword
}

// prompter returns what git.AskPass calls, from any goroutine. It blocks the
// caller until the user answers in the dialog on the UI thread or the command
// that asks is over.
func (d *passDialog) prompter(a *app) func(git.Question) git.Reply {
	return func(q git.Question) git.Reply {
		answer, ok := d.wait(a, q.Prompt, q.Done)
		return git.Reply{Answer: answer, OK: ok}
	}
}

// wait enqueues the question, wakes the UI thread, and blocks until the dialog
// answers. close answers ok=false so no worker ever stays parked. A dialog
// already closed by close answers immediately: a worker arriving after
// teardown must not park on a question nobody will ever render. The question
// shows in the tab it belongs to; when that tab is not on screen as the
// question reaches the window, it waits there and the tab on screen shows a
// toast naming its repository, once per question. When over closes first, the
// question is cancelled and next drops it from the dialog; the completion of
// the command brings the frame that does.
func (d *passDialog) wait(a *app, prompt string, over <-chan struct{}) (string, bool) {
	req := &passRequest{prompt: strings.TrimSpace(prompt), reply: make(chan passReply, 1), over: over}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return "", false
	}
	d.queue = append(d.queue, req)
	owner := d.owner
	d.mu.Unlock()
	a.post(func() { a.noteHiddenQuestion(owner) })
	select {
	case r := <-req.reply:
		return r.answer, r.ok
	case <-over:
		return "", false
	}
}

// noteHiddenQuestion tells the user, through a toast, that a credential
// question arrived in a tab other than the one on screen. It runs on the UI
// thread outside any tab swap, so the active tab is the one on screen. A
// question of the tab on screen, or of a tab already closed, needs no word.
func (a *app) noteHiddenQuestion(owner *session.Session) {
	if owner == nil || a.tabs[a.activeTab].session == owner {
		return
	}
	for _, tab := range a.tabs {
		if tab.session == owner {
			name := "A repository tab"
			if owner.HasRepo() {
				name = owner.Meta().Name
			}
			a.toast = name + " is waiting for credentials"
			return
		}
	}
}

// next shows the first question waiting, on the UI thread. Questions whose
// command is over, on screen or in the queue, give way. One the user has begun
// to answer stays: the rest of a password must not go to the next question.
func (d *passDialog) next() {
	if d.current != nil && (d.value != "" || !d.current.isOver()) {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.current, d.open, d.value = nil, false, ""
	d.queue = slices.DeleteFunc(d.queue, (*passRequest).isOver)
	if d.closed || len(d.queue) == 0 {
		return
	}
	d.current, d.queue = d.queue[0], d.queue[1:]
	d.open, d.value = true, ""
	d.seq++
}

// answer resolves the pending question and resets the dialog draft. It runs
// on the UI thread; the waiting worker wakes with the reply.
func (d *passDialog) answer(value string, ok bool) {
	if d.current == nil {
		return
	}
	d.current.reply <- passReply{answer: value, ok: ok}
	d.current, d.open, d.value = nil, false, ""
}

// close retires this repository's dialog and cancels pending questions in
// one critical section, so late workers cannot park after teardown.
func (d *passDialog) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	queued := d.queue
	d.queue = nil
	current := d.current
	d.current = nil
	d.open, d.value = false, ""
	if current != nil {
		current.reply <- passReply{ok: false}
	}
	for _, req := range queued {
		req.reply <- passReply{ok: false}
	}
}

// view renders the modal for the pending question. It is built at the end of
// the app view so the frame's modal mounts into the window-level overlay. Any
// dismissal path — Escape, clicking the backdrop, or the Cancel button — must
// answer ok=false immediately so the waiting worker never hangs. Every path
// ends in the one answer call, which resolves the pending question exactly
// once: answer resets current with the first delivery, so no dismissal
// combination can ever answer a second time.
func (d *passDialog) view(c *ui.Context, p palette) {
	d.mu.Lock()
	closed := d.closed
	d.mu.Unlock()
	if closed {
		return
	}
	d.next()
	if d.current == nil {
		return
	}
	prompt := d.current.prompt
	kind := kindOfPrompt(prompt)
	title, label, okLabel := "The remote host requires password", "Password:", "OK"
	switch kind {
	case askPassphrase:
		title, label = "Passphrase for SSH key", "Passphrase:"
	case askUsername:
		title, label = "The remote host requires user name", "User name:"
	case askYesNo:
		title, label, okLabel = "Connect to this host?", "Answer:", "Connect"
	}
	submitted := false
	dismissed, cancelled, confirmed := dialogFrame(c, p, "askpass", &d.open, title, 440, func() {
		submitted = d.content(c, p, kind, label)
	},
		dialogAction{key: "askpass-cancel", text: "Cancel", label: "Cancel"},
		// Connecting to a host whose key ssh has never seen is the user
		// trusting it: a destructive-style decision the primary button paints
		// red for, with Enter left to the focused Cancel so it can never
		// connect by accident.
		dialogAction{key: "askpass-confirm", text: okLabel, label: okLabel, destructive: kind == askYesNo})
	if confirmed || submitted {
		if kind == askYesNo {
			d.answer("yes", true)
		} else {
			d.answer(d.value, true)
		}
	}
	if cancelled || dismissed {
		d.answer("", false)
	}
}

// content builds the body of the askpass dialog: the prompt note, the input
// for password, passphrase and user name questions, and the no-persistence
// note. It reports whether the input's own Enter submitted — the single-line
// field takes the key before the frame's shortcut, so this is the only way
// Enter inside it confirms.
func (d *passDialog) content(c *ui.Context, p palette, kind passKind, label string) (submitted bool) {
	prompt := d.current.prompt
	note := prompt
	if kind == askPassphrase {
		if m := keyPrompt.FindStringSubmatch(prompt); m != nil {
			note = "Enter passphrase for SSH key '" + m[1] + "'"
		}
	}
	ui.Text(c, note).FontSize(12).TextColor(p.muted).Selectable()
	if kind == askYesNo {
		return false
	}
	// c.Key(d.seq) isolates the draft editing state and undo history of
	// each question from the previous one.
	input := ui.TextInput(c.Key(d.seq), &d.value).FillWidth().AutoFocus().Label(strings.TrimSuffix(label, ":"))
	if kind != askUsername {
		input.Password()
	}
	submitted = input.Submitted()
	ui.Text(c, "The answer goes to git or ssh for this command only. Branchline does not save it.").FontSize(11).TextColor(p.muted)
	return submitted
}
