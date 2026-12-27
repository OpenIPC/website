package boards

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// ReportChip is the chip a published report names on a board it is
// confirmed to be (reports.PublishedChips).
type ReportChip struct{ Model, Report, Chip string }

// RefreshReportChips has each board no catalogue names a chip for show the
// one its owners' reports name, and takes back one whose report was
// rejected, unlinked or corrected since (migration 078). Reports that
// disagree name none: versions of one model can have different chips. The
// list is read by load under the lock, first report first, as
// RefreshReportUnits reads its own. A board that already says what it
// should is not written.
func (im *Importer) RefreshReportChips(ctx context.Context, load func(context.Context) ([]ReportChip, error)) error {
	return pgx.BeginFunc(ctx, im.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('board-report-chips', 0))`); err != nil {
			return err
		}
		list, err := load(ctx)
		if err != nil {
			return err
		}
		named := map[string]ReportChip{}
		split := map[string]bool{}
		var order []string
		for _, c := range list {
			first, ok := named[c.Model]
			switch {
			case !ok:
				named[c.Model] = c
				order = append(order, c.Model)
			case socKey(first.Chip) != socKey(c.Chip):
				split[c.Model] = true
			}
		}
		rows, err := tx.Query(ctx, `SELECT id, soc_label, chip_from_report FROM board_models WHERE chip_from_report IS NOT NULL ORDER BY id`)
		if err != nil {
			return err
		}
		type held struct{ ID, Label, Report string }
		had, err := pgx.CollectRows(rows, pgx.RowToStructByPos[held])
		if err != nil {
			return err
		}
		kept := map[string]bool{}
		for _, h := range had {
			if c, ok := named[h.ID]; ok && !split[h.ID] && c.Chip == h.Label && c.Report == h.Report {
				kept[h.ID] = true
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE board_models SET soc = NULL, soc_label = NULL, chip_from_report = NULL WHERE id = $1`, h.ID); err != nil {
				return err
			}
			im.Log.Info("boards: a chip its report no longer names taken back", "model", h.ID, "chip", h.Label, "report", h.Report)
		}
		for _, model := range order {
			if kept[model] || split[model] {
				continue
			}
			c := named[model]
			var bare bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM board_models WHERE id = $1 AND soc IS NULL AND soc_label IS NULL)`, model).Scan(&bare); err != nil {
				return err
			}
			if !bare {
				continue
			}
			// In a savepoint: a chip SetSoC refuses (the board would be
			// another maker's) costs that board its chip, not the rest theirs.
			if err := pgx.BeginFunc(ctx, tx, func(sub pgx.Tx) error {
				if err := SetSoC(ctx, sub, model, c.Chip, im.Resolve); err != nil {
					return err
				}
				_, err := sub.Exec(ctx, `UPDATE board_models SET chip_from_report = $2 WHERE id = $1`, model, c.Report)
				return err
			}); err != nil {
				im.Log.Warn("boards: a report's chip not taken", "model", model, "chip", c.Chip, "report", c.Report, "err", err)
				continue
			}
			im.Log.Info("boards: chip named by an owner's report", "model", model, "chip", c.Chip, "report", c.Report)
		}
		return nil
	})
}
