package reports

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
)

// A member withdraws a report of theirs no maintainer has accepted yet
// (#732): a takedown they make themselves, for a wrong dump or a report to
// send afresh. One that was ever published is a maintainer's to take down:
// its stars stay after a takedown, and the same photos sent again would be
// paid again.

var (
	// ErrNotWithdrawable is a report its member cannot withdraw.
	ErrNotWithdrawable = errors.New("only a report waiting for its first review can be withdrawn; ask a maintainer to take this one down")
	// ErrWithdrawn is a decision on a report withdrawn since it was read.
	ErrWithdrawn = errors.New("this report has been withdrawn")
)

// withdrawable: the report waits, and was never published.
func (s *Store) withdrawable(ctx context.Context, q querier, id, state string) (bool, error) {
	if !Waiting(state) {
		return false, nil
	}
	var published bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM report_reviews WHERE report_id = $1 AND decision = 'publish')`, id).Scan(&published)
	return err == nil && !published, err
}

// Withdraw is member taking down their own report. Whose it is and whether
// it still waits are read under the report's lock, so a review made
// meanwhile stands. It returns what Takedown does.
func (s *Store) Withdraw(ctx context.Context, id, member, by string) ([]string, error) {
	return s.takedown(ctx, id, by, "withdrawn by its sender", func(tx pgx.Tx) error {
		var owner *string
		err := tx.QueryRow(ctx, `SELECT member_id FROM report_submissions WHERE report_id = $1`, id).Scan(&owner)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && (owner == nil || *owner != member) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		st, err := s.status(ctx, tx, id)
		if err != nil {
			return err
		}
		ok, err := s.withdrawable(ctx, tx, id, st.State)
		if err == nil && !ok {
			err = ErrNotWithdrawable
		}
		return err
	})
}

// Withdraw is POST /api/v1/club/reports/{id}/withdraw, for its signed-in
// member (internal/club decides who).
func (a *API) Withdraw(w http.ResponseWriter, r *http.Request, member, by, id string) {
	// Once the rows are gone the files go too, whether or not the browser
	// waits for the answer.
	ctx := context.WithoutCancel(r.Context())
	st := a.store()
	orphans, err := st.Withdraw(ctx, id, member, by)
	switch {
	case errors.Is(err, ErrNotFound):
		a.refuse(w, http.StatusNotFound, "no report of yours has this id")
		return
	case errors.Is(err, ErrNotWithdrawable):
		a.refuse(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		a.fail(w, "the withdrawal", err)
		return
	}
	for _, sum := range orphans {
		if _, err := st.RemoveUnreferenced(ctx, a.Files, sum); err != nil {
			a.Log.Warn("reports: a withdrawn report's file stays", "report", id, "sha256", sum, "err", err)
		}
	}
	a.Log.Info("reports: withdrawn", "report", id, "member", member, "files", len(orphans))
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "withdrawn"})
}
