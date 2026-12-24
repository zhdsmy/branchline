package app

import (
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// githubTokenAccount names the login keychain item the GitHub personal
// access token is saved under. The shape collides with no account
// SecretAccount derives from a prompt.
const githubTokenAccount = "github-token"

// githubTokenUsername is the user name the token is sent with. GitHub does
// not look at the user name of a personal access token.
const githubTokenUsername = "x-access-token"

// defaultGitHubHost is the host the token binds: every repository of
// github.com over HTTPS, no other host and no other scheme. It is a field
// on the app so tests can bind the loopback server instead.
const defaultGitHubHost = "https://github.com"

// githubTokenUIState is the GitHub section of the Git settings page: the
// input's draft, the busy flag of the keychain write in flight — which
// disables both buttons — and the raw error of the last failed write.
// errSeq increments every time an error is recorded and errRevealedSeq tracks
// the sequence already scrolled into view: the reveal fires once per recorded
// error — including when the same validation error is triggered again after
// scrolling away — and never again while it stands untouched. Every field is
// owned by the UI thread; the background write receives the token and the
// store by capture only and publishes through post.
type githubTokenUIState struct {
	draft          string
	busy           bool
	err            string
	errSeq         uint64
	errRevealedSeq uint64
}

// setErr records the section's error text and advances errSeq when non-empty
// so the next render brings the error into view once.
func (st *githubTokenUIState) setErr(msg string) {
	st.err = msg
	if msg != "" {
		st.errSeq++
	}
}

// githubTokenStateOf returns the app's GitHub token section state, creating
// it on first use. It runs on the UI thread.
func githubTokenStateOf(a *app) *githubTokenUIState {
	return appFeatureState(a, func() *githubTokenUIState { return &githubTokenUIState{} })
}

// tokenCredentials is the credential the token binds, or nil when there is
// none: the startup load or the save has not run, the keychain is missing,
// or the removal went through. It is read on the UI thread where
// a.githubToken lives; the operations capture the slice before spawning.
func (a *app) tokenCredentials() []git.Credential {
	if a.secrets == nil || a.githubToken == "" {
		return nil
	}
	return []git.Credential{{
		URL:      a.githubHostURL,
		Username: githubTokenUsername,
		Password: a.githubToken,
	}}
}

// loadGitHubToken is the startup read of the token: when the settings say
// one was saved and the keychain is there, the read runs in the background —
// the keychain must never answer on the UI thread — and the token lands in
// memory through the UI queue. SecretStore.Find does not separate a locked
// or cancelled keychain from a deleted item, so a failed read leaves the
// marker untouched and this run unbound, letting the next launch try again.
// The generation drops a completion a save or a remove overtook.
func (a *app) loadGitHubToken() {
	if a.secrets == nil || a.store == nil || !a.store.Settings().GitHubToken {
		return
	}
	secrets := a.secrets
	a.githubTokenGen++
	gen := a.githubTokenGen
	a.spawn(func() {
		token, ok := secrets.Find(githubTokenAccount)
		a.post(func() {
			if a.githubTokenGen != gen {
				return
			}
			if ok && token != "" {
				a.githubToken = token
			} else {
				a.githubToken = ""
			}
			if a.settingsWin != nil {
				a.settingsWin.Invalidate()
			}
		})
	})
}

// setGitHubTokenMarker persists only the marker: the token itself never
// enters the settings. The store rolls its own failed write back, so a
// failure changes nothing.
func (a *app) setGitHubTokenMarker(on bool) error {
	s := a.store.Settings()
	s.GitHubToken = on
	return a.store.SetSettings(s)
}

// githubTokenInvalid is the validation failure of a token with whitespace or
// a control character inside it.
const githubTokenInvalid = "The token cannot contain spaces or line breaks."

// trimmedGitHubToken is the token the draft means: edge whitespace comes
// off. What is left cannot hold a space or a control character — the
// keychain item is a single line, and git would never send it right.
func trimmedGitHubToken(draft string) (token, problem string) {
	token = strings.TrimSpace(draft)
	for _, r := range token {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", githubTokenInvalid
		}
	}
	return token, ""
}

// saveGitHubToken writes the draft to the keychain in the background, then —
// only after the write answered — flips the marker, fills the memory and
// clears the input. A keychain failure shows its scrubbed error and changes
// nothing; the marker write failing afterwards is the page's error too.
func (a *app) saveGitHubToken() {
	st := githubTokenStateOf(a)
	if st.busy || a.secrets == nil {
		return
	}
	token, problem := trimmedGitHubToken(st.draft)
	if token == "" {
		st.setErr(problem)
		return
	}
	secrets := a.secrets
	st.busy = true
	st.setErr("")
	a.githubTokenGen++
	gen := a.githubTokenGen
	a.spawn(func() {
		err := secrets.Save(githubTokenAccount, token)
		a.post(func() {
			if a.githubTokenGen != gen {
				return
			}
			st.busy = false
			if a.settingsWin != nil {
				defer a.settingsWin.Invalidate()
			}
			if err != nil {
				st.setErr("Could not save the token to the keychain: " + git.RedactText(err.Error()))
				return
			}
			if err := a.setGitHubTokenMarker(true); err != nil {
				st.setErr(git.RedactText(err.Error()))
				return
			}
			a.githubToken = token
			st.draft = ""
		})
	})
}

// removeGitHubToken deletes the keychain item in the background and, only
// after it answered, clears the marker and the memory. A failure shows its
// scrubbed error and leaves everything as it is.
func (a *app) removeGitHubToken() {
	st := githubTokenStateOf(a)
	if st.busy || a.secrets == nil {
		return
	}
	secrets := a.secrets
	st.busy = true
	st.setErr("")
	a.githubTokenGen++
	gen := a.githubTokenGen
	a.spawn(func() {
		err := secrets.Delete(githubTokenAccount)
		a.post(func() {
			if a.githubTokenGen != gen {
				return
			}
			st.busy = false
			if a.settingsWin != nil {
				defer a.settingsWin.Invalidate()
			}
			if err != nil {
				st.setErr("Could not remove the token from the keychain: " + git.RedactText(err.Error()))
				return
			}
			if err := a.setGitHubTokenMarker(false); err != nil {
				st.setErr(git.RedactText(err.Error()))
				return
			}
			a.githubToken = ""
		})
	})
}

// githubTokenSection is the GitHub part of the Git settings page, after the
// Git toolchain settings it shares nothing with: saving or removing the
// token neither reads nor writes the toolchain. Without a keychain the
// section says so and offers nothing.
func (a *app) githubTokenSection(c *ui.Context, p palette) {
	st := githubTokenStateOf(a)
	ui.Text(c, "GitHub").FontSize(13).FontWeight(600).TextColor(p.text)
	ui.Text(c, "Used for HTTPS remotes on github.com in repositories on this Mac. The token is saved in your login keychain.").FontSize(11.5).TextColor(p.muted).MaxWidth(400)
	if a.secrets == nil {
		ui.Text(c, "The keychain is not available.").FontSize(12).TextColor(p.muted)
		return
	}
	if a.githubToken != "" {
		ui.Text(c, "A token is saved.").FontSize(12.5).TextColor(p.text)
		ui.Row(c.Key("github-token-remove-row")).FillWidth().Justify(ui.Start).Children(func() {
			if ui.Button(c.Key("github-token-remove"), "Remove Token").Label("Remove Token").Disabled(st.busy).Clicked() {
				a.removeGitHubToken()
			}
		})
	} else {
		ui.Form(c, func() {
			ui.Field(c, "Personal Access Token", func() {
				in := ui.TextInput(c.Key("github-token-input"), &st.draft).FillWidth().Password().Label("GitHub personal access token").Disabled(st.busy)
				if in.Changed() {
					// The error was about the token before the edit.
					st.setErr("")
				}
			})
		})
		ui.Row(c.Key("github-token-save-row")).FillWidth().Justify(ui.Start).Children(func() {
			// Only the empty draft disables: a token whose inside fails
			// validation must stay clickable, as the click is what shows
			// the validation error.
			if ui.Button(c.Key("github-token-save"), "Save Token").Label("Save Token").Disabled(st.busy || strings.TrimSpace(st.draft) == "").Clicked() {
				a.saveGitHubToken()
			}
		})
	}
	if st.err != "" {
		errText := ui.Text(c.Key("github-token-error"), st.err).FontSize(11.5).TextColor(p.danger).MaxWidth(400)
		if st.errSeq != st.errRevealedSeq {
			// The section sits at the bottom of the page's scroll container,
			// so an error appearing under the buttons is out of view at the
			// window's default size — the validation error of a click as much
			// as the failure the background write reports later. Bring it in
			// once each time an error is recorded: the user scrolling away
			// afterwards scrolls away for good, while triggering an error
			// again brings it back into view.
			errText.ScrollIntoView()
			st.errRevealedSeq = st.errSeq
		}
	} else {
		st.errRevealedSeq = st.errSeq
	}
}
