package saga

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// noopRecorder is the test-local stand-in. The exported NoopRecorder is the
// production zero-value; this alias keeps the tests self-documenting.
type noopRecorder = NoopRecorder

func TestNewSaga_MintsItsOwnID(t *testing.T) {
	s := NewSaga(noopRecorder{})
	if s.ID() == "" {
		t.Error("expected NewSaga to mint a non-empty ID")
	}
	other := NewSaga(noopRecorder{})
	if s.ID() == other.ID() {
		t.Error("expected unique IDs across calls")
	}
}

func TestNewSagaWithID_UsesGivenID(t *testing.T) {
	s := NewSagaWithID("specific-id", noopRecorder{})
	if s.ID() != "specific-id" {
		t.Errorf("got %q, want %q", s.ID(), "specific-id")
	}
}

func TestNewSubSaga_DeterministicID(t *testing.T) {
	parent := NewSagaWithID("parent-id", noopRecorder{})
	a := parent.NewSubSaga("commission")
	b := NewSagaWithID("parent-id", noopRecorder{}).NewSubSaga("commission")
	if a.ID() != b.ID() {
		t.Errorf("sub-saga IDs should be deterministic: %s vs %s", a.ID(), b.ID())
	}
	if len(a.ID()) > 36 {
		t.Errorf("sub-saga ID exceeds 36-char ledger limit: %d chars", len(a.ID()))
	}
}

func TestNewSubSaga_DistinctKindsYieldDistinctIDs(t *testing.T) {
	parent := NewSagaWithID("parent-id", noopRecorder{})
	a := parent.NewSubSaga("commission")
	b := parent.NewSubSaga("settlement")
	if a.ID() == b.ID() {
		t.Errorf("expected different sub-saga kinds to mint different IDs, got %s twice", a.ID())
	}
}

func TestNewSubSaga_SameKindSameParentSameID(t *testing.T) {
	parent := NewSagaWithID("parent-id", noopRecorder{})
	a := parent.NewSubSaga("commission")
	b := parent.NewSubSaga("commission")
	if a.ID() != b.ID() {
		t.Errorf("same kind from same parent must yield same ID (idempotent recovery): %s vs %s", a.ID(), b.ID())
	}
}

func TestStep_NameIsStepKind(t *testing.T) {
	s := NewSaga(noopRecorder{})
	s.Add(Step{Name: StepDebitBuyer, Forward: func(ctx context.Context, st *State) error { return nil }})
	steps := s.Steps()
	if len(steps) == 0 || steps[0].Name != StepDebitBuyer {
		t.Errorf("Step.Name should be StepKind, got %v", steps)
	}
}

// With WithInterrupt a saga stops at a step whose result is unknown and rolls nothing
// back. A second run goes on from there; when it fails for good, the steps of the first
// run are undone too.
func TestExecute_InterruptAndResume(t *testing.T) {
	unknown, refused := errors.New("no answer"), errors.New("refused")
	for name, tc := range map[string]struct {
		second error // the answer to the last step in the second run
		want   string
	}{
		"goes on":     {nil, "a b, b"},
		"is undone":   {refused, "a b, b undo-a"},
		"interrupted": {unknown, "a b, b"},
	} {
		t.Run(name, func(t *testing.T) {
			var calls []string
			rec := &completedSetRecorder{completed: map[StepKind]bool{}}
			answer := unknown
			run := func() error {
				step := func(name string, err func() error) Step {
					return Step{
						Name: StepKind(name),
						Forward: func(context.Context, *State) error {
							calls = append(calls, name)
							return err()
						},
						Backward: func(context.Context, *State) error {
							calls = append(calls, "undo-"+name)
							return nil
						},
					}
				}
				return NewSagaWithID("saga", rec).
					WithInterrupt(func(err error) bool { return errors.Is(err, unknown) }).
					Add(step("a", func() error { return nil })).
					Add(step("b", func() error { return answer })).
					Execute(context.Background(), NewState())
			}

			if err := run(); !errors.Is(err, ErrInterrupted) || !errors.Is(err, unknown) {
				t.Fatalf("first run: %v", err)
			}
			rec.completed["a"] = true
			calls = append(calls, ",")
			answer = tc.second
			err := run()
			switch {
			case tc.second == nil && err != nil, tc.second == refused && !errors.Is(err, refused),
				tc.second == refused && errors.Is(err, ErrInterrupted), tc.second == unknown && !errors.Is(err, ErrInterrupted):
				t.Errorf("second run: %v", err)
			}
			if got := strings.ReplaceAll(strings.Join(calls, " "), " ,", ","); got != tc.want {
				t.Errorf("calls %q, want %q", got, tc.want)
			}
		})
	}
}

// A saga without WithInterrupt still rolls back on every error.
func TestExecute_WithoutInterruptRollsBack(t *testing.T) {
	undone := false
	err := NewSagaWithID("saga", NoopRecorder{}).
		Add(Step{Name: "a", Forward: func(context.Context, *State) error { return nil }, Backward: func(context.Context, *State) error { undone = true; return nil }}).
		Add(Step{Name: "b", Forward: func(context.Context, *State) error { return errors.New("no answer") }}).
		Execute(context.Background(), NewState())
	if err == nil || errors.Is(err, ErrInterrupted) || !undone {
		t.Errorf("err %v, undone %v", err, undone)
	}
}

func TestExecute_CancelledContextInterrupts(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	undone := false
	err := NewSagaWithID("saga", NoopRecorder{}).
		WithInterrupt(func(error) bool { return false }).
		Add(Step{Name: "a", Forward: func(context.Context, *State) error { cancel(); return nil }, Backward: func(context.Context, *State) error { undone = true; return nil }}).
		Add(Step{Name: "b", Forward: func(context.Context, *State) error { t.Error("the second step ran"); return nil }}).
		Execute(ctx, NewState())
	if !errors.Is(err, ErrInterrupted) || undone {
		t.Errorf("err %v, undone %v", err, undone)
	}
}
