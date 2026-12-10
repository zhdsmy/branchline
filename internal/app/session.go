package app

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/zhdsmy/branchline/internal/store"
)

// resolveRepoTarget parses a startup target from BRANCHLINE_OPEN, accepting
// either an SSH address (user@host:/path or ssh://...) or a local directory.
func resolveRepoTarget(raw string) (store.Repo, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return store.Repo{}, errors.New("empty repository path")
	}
	if store.IsAddress(raw) {
		r, err := store.ParseAddress(raw)
		if err != nil {
			return store.Repo{}, err
		}
		if r.Name == "" {
			r.Name = store.DefaultName(r.Path)
		}
		return r, nil
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return store.Repo{}, err
	}
	abs = filepath.Clean(abs)
	return store.Repo{
		Kind: store.Local,
		Path: abs,
		Name: store.DefaultName(abs),
	}, nil
}

// saveIgnoreSpacePref writes the ignore-whitespace choice to the store,
// leaving every other setting untouched. A failure is surfaced as a toast:
// the toggle is a global preference rather than diff content, so the panel's
// own error area — reserved for diff load failures — is not the place for it.
func saveIgnoreSpacePref(a *app, v bool) error {
	if a.store == nil {
		return nil
	}
	settings := a.store.Settings()
	settings.IgnoreSpace = v
	if err := a.store.SetSettings(settings); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
		return err
	}
	return nil
}

// saveDiffChangesOnlyPref writes the changes-only choice to the store,
// leaving every other setting untouched; a failure is surfaced as a toast,
// as the ignore-whitespace choice's is.
func saveDiffChangesOnlyPref(a *app, v bool) error {
	if a.store == nil {
		return nil
	}
	settings := a.store.Settings()
	settings.DiffChangesOnly = v
	if err := a.store.SetSettings(settings); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
		return err
	}
	return nil
}

// saveDiffContextLinesPref writes the context line count to the store with
// its explicit-choice marker, leaving every other setting untouched; a
// failure is surfaced as a toast, as the ignore-whitespace choice's is.
func saveDiffContextLinesPref(a *app, v int) error {
	if a.store == nil {
		return nil
	}
	settings := a.store.Settings()
	settings.DiffContextLines = v
	settings.DiffContextSaved = true
	if err := a.store.SetSettings(settings); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
		return err
	}
	return nil
}

// saveDiffWrapPref writes the line-wrapping choice to the store, leaving
// every other setting untouched; a failure is surfaced as a toast, as the
// ignore-whitespace choice's is.
func saveDiffWrapPref(a *app, v bool) error {
	if a.store == nil {
		return nil
	}
	settings := a.store.Settings()
	settings.DiffWrap = v
	if err := a.store.SetSettings(settings); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
		return err
	}
	return nil
}
