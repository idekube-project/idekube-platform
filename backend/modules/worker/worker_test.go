package worker

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/worker/store"
)

func TestNudgeRevisionsWakesSessionsNonBlocking(t *testing.T) {
	s1 := &session{tellCh: make(chan struct{}, 1)}
	s2 := &session{tellCh: make(chan struct{}, 1)}
	w := &Workers{sessions: map[*session]struct{}{s1: {}, s2: {}}}

	// Multiple nudges coalesce into one signal without blocking.
	w.NudgeRevisions()
	w.NudgeRevisions()

	for i, s := range []*session{s1, s2} {
		select {
		case <-s.tellCh:
		default:
			t.Fatalf("session %d was not woken", i)
		}
		select {
		case <-s.tellCh:
			t.Fatalf("session %d received duplicate wake", i)
		default:
		}
	}
}

func TestStateCacheAndInvalidation(t *testing.T) {
	id := uuid.New()
	w := &Workers{
		stateCache: store.StateRow{InstallationID: id, Epoch: 42},
		stateAt:    time.Now(),
	}
	got, err := w.state(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.InstallationID != id || got.Epoch != 42 {
		t.Fatalf("got %+v, want epoch 42", got)
	}

	w.invalidateState()
	w.stateMu.Lock()
	cleared := w.stateAt.IsZero()
	w.stateMu.Unlock()
	if !cleared {
		t.Fatal("invalidateState did not clear stateAt")
	}
}

func TestLoadOfUsesLoadOneAndFallsBackToLoad(t *testing.T) {
	target := uuid.New()
	other := uuid.New()
	var fullWorkspaceCalled, singleWorkspaceCalled, fullVolumeCalled int

	w := &Workers{}
	w.Resource(Resource{
		Kind: "workspace",
		Load: func(context.Context, db.DBTX) (map[uuid.UUID]Load, error) {
			fullWorkspaceCalled++
			return map[uuid.UUID]Load{target: {Count: 99}}, nil
		},
		LoadOne: func(_ context.Context, _ db.DBTX, id uuid.UUID) (Load, error) {
			singleWorkspaceCalled++
			if id != target {
				t.Fatalf("unexpected worker id %s", id)
			}
			return Load{Count: 3, Running: 2, CPUm: 1000}, nil
		},
	})
	w.Resource(Resource{
		Kind: "volume",
		Load: func(context.Context, db.DBTX) (map[uuid.UUID]Load, error) {
			fullVolumeCalled++
			return map[uuid.UUID]Load{target: {Count: 5}, other: {Count: 7}}, nil
		},
	})

	wsLoad, err := w.loadOf(context.Background(), nil, "workspace", target)
	if err != nil {
		t.Fatal(err)
	}
	if wsLoad.Count != 3 || wsLoad.Running != 2 || wsLoad.CPUm != 1000 {
		t.Fatalf("got %+v, want {Count:3 Running:2 CPUm:1000}", wsLoad)
	}
	if singleWorkspaceCalled != 1 || fullWorkspaceCalled != 0 || fullVolumeCalled != 0 {
		t.Fatalf("calls: singleWs=%d fullWs=%d fullVol=%d", singleWorkspaceCalled, fullWorkspaceCalled, fullVolumeCalled)
	}

	all, err := w.loadsOf(context.Background(), nil, target)
	if err != nil {
		t.Fatal(err)
	}
	if all["workspace"].Count != 3 || all["volume"].Count != 5 {
		t.Fatalf("got %+v", all)
	}
	if singleWorkspaceCalled != 2 || fullWorkspaceCalled != 0 || fullVolumeCalled != 1 {
		t.Fatalf("calls after loadsOf: singleWs=%d fullWs=%d fullVol=%d", singleWorkspaceCalled, fullWorkspaceCalled, fullVolumeCalled)
	}
}

func TestDrainStatusParsing(t *testing.T) {
	for _, empty := range [][]byte{nil, []byte(""), []byte("{}"), []byte("null")} {
		got, err := drainStatusOf(empty)
		if err != nil || got != nil {
			t.Fatalf("empty %q: got %+v, err=%v", empty, got, err)
		}
	}
	got, err := drainStatusOf([]byte(`{"phase":"archiving","workspaces_remaining":0,"volumes_remaining":3}`))
	if err != nil || got == nil || got.Phase != "archiving" || got.VolumesRemaining != 3 {
		t.Fatalf("unexpected parsed drain status: %+v, err=%v", got, err)
	}
}
