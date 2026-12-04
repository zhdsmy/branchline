package repository

import (
	"errors"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// flowFixture is a Reader that also implements git.FlowConfigReader with a
// scripted read outcome, mirroring capFixture of the capability probe.
type flowFixture struct {
	readerFixture
	flow    git.FlowConfig
	flowErr error
}

func (f *flowFixture) FlowConfig() (git.FlowConfig, error) {
	if err := f.read("flow"); err != nil {
		return git.FlowConfig{}, err
	}
	return f.flow, f.flowErr
}

// The git-flow configuration rides the same fan-out the other reads use: it
// is read once, never before StatusOpts, and lands in the snapshot.
func TestLoadFlowConfigRidesFanOut(t *testing.T) {
	flow := git.FlowConfig{Main: "main", Develop: "develop", Feature: "feature/", Release: "release/", Hotfix: "hotfix/", Tag: "v"}
	f := &flowFixture{flow: flow}
	s, err := Load(f, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if countCalls(&f.readerFixture, "flow") != 1 {
		t.Fatalf("flow config reads = %v, want exactly one", f.calls)
	}
	if f.premature || f.calls[0] != "status" {
		t.Fatalf("flow read ran before status established the connection: %v", f.calls)
	}
	if s.Flow != flow || s.FlowErr != nil {
		t.Fatalf("snapshot flow = %+v err=%v, want %+v with no error", s.Flow, s.FlowErr, flow)
	}
}

// A failed git-flow read never fails the load: the snapshot stays complete,
// Flow is zero, and the error is preserved for the caller.
func TestLoadFlowConfigErrorNeverFailsLoad(t *testing.T) {
	flowErr := errors.New("config: exec failed")
	f := &flowFixture{flowErr: flowErr}
	s, err := Load(f, Options{})
	if err != nil {
		t.Fatalf("flow read failure broke the load: %v", err)
	}
	if len(s.Commits) != 1 || s.Status.Branch != "main" {
		t.Fatalf("snapshot incomplete after flow read failure: %+v", s)
	}
	if s.Flow != (git.FlowConfig{}) {
		t.Fatalf("failed flow read produced a configuration: %+v", s.Flow)
	}
	if !errors.Is(s.FlowErr, flowErr) {
		t.Fatalf("FlowErr = %v, want %v", s.FlowErr, flowErr)
	}
}

// A Reader without FlowConfigReader is never asked: the load completes, the
// flow state stays zero with no error, and the fixed nine-call sequence of
// the plain fixture keeps its shape.
func TestLoadReaderWithoutFlowConfigReaderUnaffected(t *testing.T) {
	f := &readerFixture{}
	s, err := Load(f, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if countCalls(f, "flow") != 0 {
		t.Fatalf("flow read ran on a reader without the interface: %v", f.calls)
	}
	if s.Flow != (git.FlowConfig{}) || s.FlowErr != nil {
		t.Fatalf("snapshot flow = %+v err=%v, want zero with no error", s.Flow, s.FlowErr)
	}
}
