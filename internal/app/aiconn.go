package app

import (
	"context"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/ai"
	"github.com/dmtrkzntsv/twillingate/internal/store"
)

// aiConnStore is the store as the cloud AI connection sees it
// (ai.ConnStore): ai imports no store, so the rows cross here.
type aiConnStore struct{ st store.Store }

func toAIConn(c store.AIConnection) ai.Connection { return ai.Connection(c) }

func fromAIConn(c ai.Connection) store.AIConnection { return store.AIConnection(c) }

func (a aiConnStore) AIConnection(ctx context.Context) (ai.Connection, error) {
	c, err := a.st.AIConnection(ctx)
	return toAIConn(c), err
}

func (a aiConnStore) InstallAIConnection(ctx context.Context, gen int64, c ai.Connection) (ai.Connection, bool, error) {
	prev, ok, err := a.st.InstallAIConnection(ctx, gen, fromAIConn(c))
	return toAIConn(prev), ok, err
}

func (a aiConnStore) RotateAIRefresh(ctx context.Context, gen int64, refresh, grant string, now time.Time) (bool, error) {
	return a.st.RotateAIRefresh(ctx, gen, refresh, grant, now)
}

func (a aiConnStore) LeaseAIRedeem(ctx context.Context, now, until time.Time) (bool, error) {
	return a.st.LeaseAIRedeem(ctx, now, until)
}

func (a aiConnStore) ReleaseAIRedeem(ctx context.Context, until time.Time) error {
	return a.st.ReleaseAIRedeem(ctx, until)
}

func (a aiConnStore) BreakAIConnection(ctx context.Context, gen int64, reason string, now time.Time) (bool, error) {
	return a.st.BreakAIConnection(ctx, gen, reason, now)
}

func (a aiConnStore) SetAIError(ctx context.Context, gen int64, msg string) error {
	return a.st.SetAIError(ctx, gen, msg)
}
