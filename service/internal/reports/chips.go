package reports

import (
	"context"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/OpenIPC/website/service/internal/boards"
)

var (
	startsWithDigit = regexp.MustCompile(`^[0-9]`)
	// A family rather than a part: ipctool's SSC33X, SSC37X.
	chipFamily = regexp.MustCompile(`(?i)^SSC[0-9]+X$`)
)

// partNumber is a report's chip as the catalogue writes it -- ipctool
// leaves HiSilicon's and Goke's prefixes off (3518EV200, 7205V300) -- or ""
// where it names no one part.
func partNumber(vendor, model string) string {
	model = strings.TrimSpace(model)
	switch {
	case !strings.ContainsAny(model, "0123456789"), chipFamily.MatchString(model):
		return ""
	case startsWithDigit.MatchString(model) && strings.EqualFold(vendor, "HiSilicon"):
		return "Hi" + model
	case startsWithDigit.MatchString(model) && strings.EqualFold(vendor, "Goke"):
		return "GK" + model
	case startsWithDigit.MatchString(model):
		return ""
	}
	return model
}

// PublishedChips lists the chip each published report names, as a
// maintainer corrected it, on every board it is confirmed to be, the first
// received first.
func (s *Store) PublishedChips(ctx context.Context) ([]boards.ReportChip, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT rm.model_id, r.id, c.chip_vendor, c.chip_model
		FROM reports r
		JOIN report_models rm ON rm.report_id = r.id AND rm.certainty = $1
		JOIN report_chip c ON c.report_id = r.id AND c.chip_model <> ''
		WHERE (SELECT decision FROM report_reviews rv WHERE rv.report_id = r.id ORDER BY rv.id DESC LIMIT 1) = 'publish'
		ORDER BY r.received_at, r.id, rm.model_id`, Confirmed)
	if err != nil {
		return nil, err
	}
	var out []boards.ReportChip
	var model, report, vendor, chip string
	_, err = pgx.ForEachRow(rows, []any{&model, &report, &vendor, &chip}, func() error {
		if part := partNumber(vendor, chip); part != "" {
			out = append(out, boards.ReportChip{Model: model, Report: report, Chip: part})
		}
		return nil
	})
	return out, err
}
