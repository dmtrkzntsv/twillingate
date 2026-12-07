package app

import (
	"context"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/ai"
	"github.com/dmtrkzntsv/twillingate/internal/api"
	"github.com/dmtrkzntsv/twillingate/internal/store"
)

// cloudStatus is the cloud connection as ai_status reads it
// (*ai.CloudSource).
type cloudStatus interface {
	Status(ctx context.Context) (ai.CloudStatus, error)
}

// checkerErrors is the spam checker's last error (*spam.Checker).
type checkerErrors interface {
	LastError() string
	ClearLastErrorBefore(t time.Time)
}

// aiStatusOf completes s, what AI_DSN says, with the cloud connection's
// state and the checker's last error, either nil when it does not run in
// this process. The connection's own error comes first: it says why AI is
// off. A checker error from before the connection's last install or
// refresh is cleared, not shown: a repair (another process's included,
// as the store has it) answers it.
func aiStatusOf(ctx context.Context, s api.AIStatus, cloud cloudStatus, checker checkerErrors) (api.AIStatus, error) {
	if cloud != nil {
		c, err := cloud.Status(ctx)
		if err != nil {
			return api.AIStatus{}, err
		}
		s.Connected, s.Paused, s.Account, s.LastError = c.Connected, c.Paused, c.Account, c.LastError
		if checker != nil && c.RefreshedAt != nil {
			checker.ClearLastErrorBefore(*c.RefreshedAt)
		}
	}
	if checker != nil && s.LastError == "" {
		s.LastError = checker.LastError()
	}
	return s, nil
}

// aiConnStore is the store as the cloud AI connection sees it
// (ai.ConnStore): ai imports no store, so the rows cross here.
type aiConnStore struct{ st store.Store }

func toAIConn(c store.AIConnection) ai.Connection { return ai.Connection(c) }

func fromAIConn(c ai.Connection) store.AIConnection { return store.AIConnection(c) }

func (a aiConnStore) AIConnection(ctx context.Context) (ai.Connection, error) {
	c, err := a.st.AIConnection(ctx)
	return toAIConn(c), err
}

func (a aiConnStore) InstallAIConnection(ctx context.Context, gen int64, c ai.Connection) (int64, bool, error) {
	return a.st.InstallAIConnection(ctx, gen, fromAIConn(c))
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
