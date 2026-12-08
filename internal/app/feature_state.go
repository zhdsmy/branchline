package app

import "reflect"

// featureState returns the active repository tab's state of type T, made by
// newState on first use. Feature files keep their per-repository UI state
// here instead of adding fields to app, so a new feature does not edit
// app.go. The state lives in the active tab's repoUIState and switches away
// with it; states the whole window shares belong to appFeatureState. A type
// registered there resolves here too, so callers written before the split
// observe the application-wide state production writes — but a state
// created here never crosses into the application-wide map. UI thread
// only, like every other app field.
func featureState[T any](a *app, newState func() *T) *T {
	key := reflect.TypeFor[T]()
	if a.repoUIState.featureStates != nil {
		if st, ok := a.repoUIState.featureStates[key]; ok {
			return st.(*T)
		}
	}
	if st, ok := a.appFeatures[key]; ok {
		return st.(*T)
	}
	if a.repoUIState.featureStates == nil {
		a.repoUIState.featureStates = map[reflect.Type]any{}
	}
	st := newState()
	a.repoUIState.featureStates[key] = st
	return st
}

// appFeatureState returns a's application-wide state of type T, made by
// newState on first use. The state lives in appFeatures as long as the
// window: one instance shared by every repository tab, for the features
// that belong to the application rather than to one repository. UI thread
// only, like every other app field.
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
