package app

import "reflect"

// featureState returns the active repository tab's state of type T, made
// by newState on first use. New feature states default to per-tab here
// instead of adding fields to app, so a new feature does not edit app.go.
// a.featureStates is the embedded repoUIState's map, so the state lives
// in the active tab and switches away with it; only states shared by the
// whole window belong in appFeatureState.
//
// Checking appFeatures first keeps a type registered application-wide
// resolving to that single shared instance even if a pre-split caller
// read it through featureState before appFeatureState ran, preventing a
// per-tab copy from diverging; a state created here still lands only in
// the active tab's map. UI thread only, like every other app field.
func featureState[T any](a *app, newState func() *T) *T {
	key := reflect.TypeFor[T]()
	if st, ok := a.appFeatures[key]; ok {
		return st.(*T)
	}
	if st, ok := a.featureStates[key]; ok {
		return st.(*T)
	}
	if a.featureStates == nil {
		a.featureStates = map[reflect.Type]any{}
	}
	st := newState()
	a.featureStates[key] = st
	return st
}

// appFeatureState returns a's application-wide state of type T, made by
// newState on first use. Use this only for features that belong to the
// whole window rather than to one repository tab; new feature states
// default to featureState. The state lives in appFeatures as long as the
// window: one instance shared by every repository tab. UI thread only,
// like every other app field.
func appFeatureState[T any](a *app, newState func() *T) *T {
	if a.appFeatures == nil {
		a.appFeatures = map[reflect.Type]any{}
	}
	key := reflect.TypeFor[T]()
	if st, ok := a.appFeatures[key]; ok {
		return st.(*T)
	}
	st := newState()
	a.appFeatures[key] = st
	return st
}
