package builds

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/OpenIPC/website/service/internal/firmware"
	"github.com/jackc/pgx/v5/pgxpool"
)

// LoadIndex reads the firmware index out of the builds tables: for each asset
// name the newest retained build that published it (firmware and u-boot), the
// aliases of the newest firmware build that sent any, and each firmware
// platform's newest flash fit. Builder's generic builds of the FPV editions
// are added under the names firmware would give them (#390), with their fits;
// firmware wins a name both publish.
func LoadIndex(ctx context.Context, pool *pgxpool.Pool) (*firmware.Index, error) {
	var newest string
	err := pool.QueryRow(ctx, `SELECT id FROM builds WHERE source = 'firmware' ORDER BY built_at DESC, id DESC LIMIT 1`).Scan(&newest)
	if err != nil {
		return nil, firmware.ErrNoIndex{Err: fmt.Errorf("no firmware build stored: %w", err)}
	}

	rows, err := pool.Query(ctx, `
		SELECT DISTINCT ON (a.name) a.name, a.size, a.sha256, b.release, b.built_at, b.id
		FROM build_assets a JOIN builds b ON b.id = a.build_id
		WHERE b.source IN ('firmware', 'uboot')
		ORDER BY a.name, b.built_at DESC, b.id DESC`)
	if err != nil {
		return nil, err
	}
	var assets []firmware.Asset
	built := map[string]buildOrder{}
	for rows.Next() {
		var a firmware.Asset
		var sha string
		var at buildOrder
		if err := rows.Scan(&a.Name, &a.Size, &sha, &a.Release, &at.at, &at.id); err != nil {
			rows.Close()
			return nil, err
		}
		a.Digest = "sha256:" + sha
		assets = append(assets, a)
		built[a.Name] = at
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	assets = dropSupersededPlain(assets, built)
	published, err := loadPublished(ctx, pool)
	if err != nil {
		return nil, err
	}
	assets = dropRetiredEditions(assets, published)
	builder, err := loadBuilderEditions(ctx, pool)
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for _, a := range assets {
		taken[a.Name] = true
	}
	for _, a := range builder {
		if !taken[a.Name] {
			taken[a.Name] = true
			assets = append(assets, a)
		}
	}

	aliases := map[string]string{}
	rows, err = pool.Query(ctx, `
		SELECT chip, model FROM build_aliases WHERE build_id = (
			SELECT b.id FROM builds b
			WHERE b.source = 'firmware' AND EXISTS (SELECT 1 FROM build_aliases x WHERE x.build_id = b.id)
			ORDER BY b.built_at DESC, b.id DESC LIMIT 1)`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var chip, model string
		if err := rows.Scan(&chip, &model); err != nil {
			rows.Close()
			return nil, err
		}
		aliases[chip] = model
	}
	rows.Close()

	fits := map[string]firmware.Fit{}
	rows, err = pool.Query(ctx, `
		SELECT DISTINCT ON (r.platform) r.platform, r.flash_mb, coalesce(r.kernel_used_kb, 0), coalesce(r.rootfs_used_kb, 0)
		FROM platform_reports r JOIN builds b ON b.id = r.build_id
		WHERE b.source = 'firmware' AND r.flash_mb IS NOT NULL
		ORDER BY r.platform, b.built_at DESC, b.id DESC`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var plat string
		var f firmware.Fit
		if err := rows.Scan(&plat, &f.FlashMB, &f.KernelKB, &f.RootfsKB); err != nil {
			rows.Close()
			return nil, err
		}
		fits[plat] = f
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Builder's size reports name a generic build by its platform --
	// ssc338q-fpv or ssc338q_rubyfpv_generic -- and carry its board and
	// variant, which is the key a fit is looked up by. One that does not
	// measure both partitions is no report: the wizard then keeps the build
	// off 8 MB, rather than reading the missing sizes as zero.
	rows, err = pool.Query(ctx, `
		SELECT DISTINCT ON (r.board, r.variant) r.board, r.variant, r.flash_mb,
			r.kernel_used_kb, r.rootfs_used_kb
		FROM platform_reports r JOIN builds b ON b.id = r.build_id
		WHERE b.source = 'builder' AND r.flash_mb IS NOT NULL
		  AND r.kernel_used_kb IS NOT NULL AND r.rootfs_used_kb IS NOT NULL
		  AND r.variant = ANY($1)
		  AND (r.platform = r.board || '-' || r.variant OR r.platform = r.board || '_' || r.variant || '_generic')
		ORDER BY r.board, r.variant, b.built_at DESC, b.id DESC`, firmware.FPVEditions)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var board, variant string
		var f firmware.Fit
		if err := rows.Scan(&board, &variant, &f.FlashMB, &f.KernelKB, &f.RootfsKB); err != nil {
			rows.Close()
			return nil, err
		}
		if _, ok := fits[board+"-"+variant]; !ok {
			fits[board+"-"+variant] = f
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	devices, err := loadBuilderDevices(ctx, pool, fits)
	if err != nil {
		return nil, err
	}
	return firmware.NewIndex(newest, append(assets, devices...), aliases, fits), nil
}

// loadBuilderDevices is the newest retained split NOR package of each camera
// model builder builds for, under its own name, with the flash fit its size
// report gives added to fits.
func loadBuilderDevices(ctx context.Context, pool *pgxpool.Pool, fits map[string]firmware.Fit) ([]firmware.Asset, error) {
	rows, err := pool.Query(ctx, `
		SELECT DISTINCT ON (a.name) a.name, a.size, a.sha256, b.release,
			coalesce(r.flash_mb, 0), coalesce(r.kernel_used_kb, 0), coalesce(r.rootfs_used_kb, 0),
			coalesce(r.board, '')
		FROM build_assets a JOIN builds b ON b.id = a.build_id
		LEFT JOIN platform_reports r ON r.build_id = b.id AND r.platform || '-nor-split.tgz' = a.name
		WHERE b.source = 'builder' AND a.name LIKE '%-nor-split.tgz'
		ORDER BY a.name, b.built_at DESC, b.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []firmware.Asset
	for rows.Next() {
		a := firmware.Asset{Repo: firmware.RepoBuilder}
		var sha string
		var f firmware.Fit
		if err := rows.Scan(&a.Name, &a.Size, &sha, &a.Release, &f.FlashMB, &f.KernelKB, &f.RootfsKB, &f.Board); err != nil {
			return nil, err
		}
		board, edition, device, ok := firmware.BuilderDevice(a.Name)
		if !ok {
			continue
		}
		a.Digest = "sha256:" + sha
		fits[firmware.DeviceName(board, edition, device)] = f
		out = append(out, a)
	}
	return out, rows.Err()
}

// loadPublished is, per board and storage, the editions each retained
// firmware build published there: what dropRetiredEditions counts.
func loadPublished(ctx context.Context, pool *pgxpool.Pool) (map[place]map[buildOrder]map[string]bool, error) {
	rows, err := pool.Query(ctx, `
		SELECT a.name, b.built_at, b.id
		FROM build_assets a JOIN builds b ON b.id = a.build_id
		WHERE b.source = 'firmware'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	published := map[place]map[buildOrder]map[string]bool{}
	for rows.Next() {
		var name string
		var b buildOrder
		if err := rows.Scan(&name, &b.at, &b.id); err != nil {
			return nil, err
		}
		p, e, ok := editionOf(name)
		if !ok {
			continue
		}
		if published[p] == nil {
			published[p] = map[buildOrder]map[string]bool{}
		}
		if published[p][b] == nil {
			published[p][b] = map[string]bool{}
		}
		published[p][b][e] = true
	}
	return published, rows.Err()
}

// loadBuilderEditions is the newest retained builder build of each generic
// FPV edition tarball, indexed under openipc.<board>-<storage>-<edition>.tgz.
// Two upstream names can claim one edition (a devices/common build and a
// _generic device); the newer build wins, and on a tie the openipc. name.
func loadBuilderEditions(ctx context.Context, pool *pgxpool.Pool) ([]firmware.Asset, error) {
	rows, err := pool.Query(ctx, `
		SELECT DISTINCT ON (a.name) a.name, a.size, a.sha256, b.release, b.built_at
		FROM build_assets a JOIN builds b ON b.id = a.build_id
		WHERE b.source = 'builder' AND a.name LIKE '%.tgz'
		ORDER BY a.name, b.built_at DESC, b.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type cand struct {
		a  firmware.Asset
		at time.Time
	}
	best := map[string]cand{}
	for rows.Next() {
		var a firmware.Asset
		var sha string
		var at time.Time
		if err := rows.Scan(&a.Name, &a.Size, &sha, &a.Release, &at); err != nil {
			return nil, err
		}
		board, storage, edition, ok := firmware.BuilderEdition(a.Name)
		if !ok {
			continue
		}
		a.Digest = "sha256:" + sha
		a.Repo = firmware.RepoBuilder
		name := firmware.IndexName(board, storage, edition)
		if a.Name != name {
			a.File, a.Name = a.Name, name
		}
		prev, seen := best[name]
		if seen && (prev.at.After(at) || (prev.at.Equal(at) && prev.a.File == "")) {
			continue
		}
		best[name] = cand{a, at}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]firmware.Asset, 0, len(best))
	for _, c := range best {
		out = append(out, c.a)
	}
	return out, nil
}

// Source keeps the current index in memory and replaces it when a build is
// stored: it LISTENs on Channel, so a push reaches every process within the
// time of one query, and nothing is re-read on a timer.
type Source struct {
	Pool *pgxpool.Pool
	Log  *slog.Logger
	// Changed runs after every successful reload, with the new index -- the
	// firmware role evicts what the index no longer describes.
	Changed func(*firmware.Index)

	mu      sync.RWMutex
	current *firmware.Index
	err     error
}

func (s *Source) Current() (*firmware.Index, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.current == nil {
		if s.err != nil {
			return nil, s.err
		}
		return nil, firmware.ErrNoIndex{Err: errors.New("not loaded yet")}
	}
	return s.current, nil
}

func (s *Source) reload(ctx context.Context, why string) {
	idx, err := LoadIndex(ctx, s.Pool)
	s.mu.Lock()
	if err != nil {
		s.err = err
		s.mu.Unlock()
		s.Log.Warn("builds: index not loaded", "why", why, "err", err)
		return
	}
	changed := s.current == nil || s.current.Fingerprint() != idx.Fingerprint()
	s.current, s.err = idx, nil
	s.mu.Unlock()
	s.Log.Info("builds: index loaded", "why", why, "build", idx.Build, "assets", len(idx.Assets()))
	if changed && s.Changed != nil {
		s.Changed(idx)
	}
}

// Run loads the index and then follows notifications until ctx ends. A lost
// connection is re-established and followed by a reload, because a build
// stored while it was down sent a notification nobody heard.
func (s *Source) Run(ctx context.Context) {
	s.reload(ctx, "start")
	backoff := time.Second
	for ctx.Err() == nil {
		err := s.listen(ctx)
		if ctx.Err() != nil {
			return
		}
		s.Log.Warn("builds: notifications lost, reconnecting", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, time.Minute)
		s.reload(ctx, "reconnected")
	}
}

func (s *Source) listen(ctx context.Context) error {
	conn, err := s.Pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "LISTEN "+Channel); err != nil {
		return err
	}
	for {
		n, err := conn.Conn().WaitForNotification(ctx)
		if err != nil {
			return err
		}
		s.reload(ctx, "build "+n.Payload)
	}
}

// dropSupersededPlain leaves out a plain NOR package whose split package was
// published by a newer build than the plain one's newest. A board that goes
// split-only (hi3516ev300 and hi3518ev300 lite and ultimate) stops
// publishing the plain package, but the index keeps each name's newest
// retained build, so the last plain package would otherwise stay on offer as
// fixed slots for the whole retention period. A board that publishes both
// does so in the same build and keeps both; a board whose build failed
// publishes neither and keeps both as they were.
func dropSupersededPlain(assets []firmware.Asset, built map[string]buildOrder) []firmware.Asset {
	out := assets[:0]
	for _, a := range assets {
		if board, storage, edition, ok := ParseAssetName(a.Name); ok && storage == "nor" {
			if at, split := built[firmware.SplitName(board, edition)]; split && at.newer(built[a.Name]) {
				continue
			}
		}
		out = append(out, a)
	}
	return out
}

// retiredAfter is how many newer firmware builds must publish a board and
// storage without one of its editions before that edition counts as retired
// rather than as a failed build. Counted in builds, not hours: a nightly that
// finds nothing changed publishes nothing, so a quiet week is one build apart.
const retiredAfter = 3

// editionOf places a firmware package: its board and storage, and the edition
// with plain and split read as one.
type place struct{ board, storage string }

func editionOf(name string) (place, string, bool) {
	if plain, ok := strings.CutSuffix(name, "-split.tgz"); ok {
		name = plain + ".tgz"
	}
	board, storage, edition, ok := ParseAssetName(name)
	return place{board, storage}, edition, ok
}

// dropRetiredEditions leaves out an edition of a board and storage once
// retiredAfter firmware builds newer than its newest package published that
// board and storage without it. The boards on a glibc toolchain went
// ultimate-only (16 MB NOR, NAND and eMMC parts, OpenIPC/firmware), and like
// a plain package replaced by a split one, the last lite package would
// otherwise stay on offer, with its old release's links, for the whole
// retention period. Plain and split are one edition here: lite published
// split-only is not retired by its own older plain package, which
// dropSupersededPlain handles. A failed build of one edition is a build or
// two without it; a board whose whole build failed publishes no edition and
// keeps them all.
//
// published is, per board and storage, the editions each firmware build
// published there.
func dropRetiredEditions(assets []firmware.Asset, published map[place]map[buildOrder]map[string]bool) []firmware.Asset {
	newest := map[place]map[string]buildOrder{}
	for p, builds := range published {
		newest[p] = map[string]buildOrder{}
		for b, editions := range builds {
			for e := range editions {
				if cur, seen := newest[p][e]; !seen || b.newer(cur) {
					newest[p][e] = b
				}
			}
		}
	}
	out := assets[:0]
	for _, a := range assets {
		if p, e, ok := editionOf(a.Name); ok {
			if mine, seen := newest[p][e]; seen {
				without := 0
				for b := range published[p] {
					if b.newer(mine) {
						without++
					}
				}
				if without >= retiredAfter {
					continue
				}
			}
		}
		out = append(out, a)
	}
	return out
}

// buildOrder is where a build stands in the order the index query ranks
// them: built_at, then id when two builds share a timestamp.
type buildOrder struct {
	at time.Time
	id string
}

func (b buildOrder) newer(o buildOrder) bool {
	if !b.at.Equal(o.at) {
		return b.at.After(o.at)
	}
	return b.id > o.id
}
