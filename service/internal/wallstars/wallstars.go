// Package wallstars is the OpenIPC Club's stars for keeping a camera on the
// Open Wall (migration 024).
//
// A member links a camera by making it upload a one-time code: /club gives
// the code, the member pastes it into the camera's WebUI (the OpenWall
// caption on firmware already in the field, a Club code field on firmware
// that has one), and the first frame the wall publishes with it links the
// camera (Claim). A MAC alone proves nothing -- anyone can upload as any MAC
// -- but only someone who controls a camera can make it send the code.
//
// Stars are never written by the upload. Settle, run nightly with the purge,
// reads what each linked camera did and writes the difference between what
// it has earned and what the ledger already holds:
//
//   - JoinStars once the camera meets the home page's bar: uploading for
//     snapshots.ShowcaseMinAge, on snapshots.ShowcaseMinDays qualifying days.
//     That bar exists so a new camera cannot deface the front page; here it
//     makes a faked camera cost a month of keeping it alive. A member is
//     paid it once for each chip and sensor (#701), at most MaxJoins times:
//     the chip has to be one the catalogue knows, but a sensor is whatever
//     the upload says.
//   - MonthStars for every further MonthDays qualifying days.
//   - RareStars with the join, when no other mature camera on the wall has
//     its chip, or none has its sensor.
//
// A qualifying day is one with a frame worth showing (lit) and frames that
// changed during it (varied): a camera looping one stock picture earns
// nothing. Only days since the camera was linked count, and its month on the
// wall runs from the later of its first frame and its link, so linking an
// established camera pays nothing until it has earned it. A member has
// MaxCameras slots, given to the earliest linked first; an unlinked camera
// holds none, nor does one silent for ReleaseDays, which has it back when it
// sends again if no other camera took it. An
// award is paid once per camera and reason, ever, and a camera that starts
// counting again goes on from the awards its member was paid for it.
//
// A code never moves a camera that is linked to another member: anyone can
// upload as any MAC, so the owner unlinks it first (or a maintainer does).
// Claim, the settlement's awards and Revoke each hold the camera's lock
// (lockCamera), so a link that moves or a camera revoked during a settlement
// cannot be paid against what the settlement read before.
package wallstars

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/OpenIPC/website/service/internal/snapshots"
)

const (
	JoinStars  = 5
	MonthStars = 1
	RareStars  = 2
	// MonthDays: qualifying days per further star.
	MonthDays = 30
	// MaxCameras: how many of one member's cameras earn stars.
	MaxCameras = 10
	// MaxJoins: how many joins one member is ever paid. Slots free up, so
	// without it cameras swapped every month would each be paid one.
	MaxJoins = 10
	// CodeTTL: how long a code from /club can link a camera.
	CodeTTL = 24 * time.Hour
	// CodesPerDay: how many codes a member may ask for in a day.
	CodesPerDay = 20
	// SilentDays: a linked camera with no frame for this long is reported
	// to its owner, once per silence.
	SilentDays = 2
	// ReleaseDays: a linked camera with no frame for this long gives up its
	// slot until it sends again.
	ReleaseDays = 30
)

// JoinDays and JoinAge are the home page's bar (snapshots.Showcase).
const (
	JoinDays = snapshots.ShowcaseMinDays
	JoinAge  = snapshots.ShowcaseMinAge
)

// Milestones are the qualifying-day counts the owner is told about.
var Milestones = []int{100, 365}

// Store is the links, the codes and the ledger.
type Store struct {
	DB *pgxpool.Pool
	// Token is the camera's public name (snapshots.Store.CameraToken).
	Token func(mac string) string
	// SoC is the catalogue's name for a chip as an upload names it, "" when
	// the catalogue has none (catalogue.Reported). Unset, every name is taken as it is.
	SoC func(name string) string
}

// ErrTooMany is a member asking for more codes than CodesPerDay.
var ErrTooMany = errors.New("too many codes today; use the one you have")

// Code is a link code as /club shows it.
type Code struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expires_at"`
	// Blocked: a camera sent it, but that camera is linked to another member.
	Blocked bool `json:"blocked,omitempty"`
}

func newCode() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	out := []byte("club-")
	for i, c := range b {
		if i == 4 {
			out = append(out, '-')
		}
		out = append(out, snapshots.ClubCodeAlphabet[int(c)%len(snapshots.ClubCodeAlphabet)])
	}
	return string(out)
}

// CurrentCode is the member's newest code that can still link a camera, or nil.
func (s *Store) CurrentCode(ctx context.Context, member string) (*Code, error) {
	c := &Code{}
	err := s.DB.QueryRow(ctx, `SELECT code, expires_at, blocked_at IS NOT NULL FROM club_camera_codes
		WHERE member_id = $1 AND used_at IS NULL AND expires_at > now()
		ORDER BY created_at DESC LIMIT 1`, member).Scan(&c.Code, &c.ExpiresAt, &c.Blocked)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return c, err
}

// NewCode gives the member a fresh code; the ones they had stop working.
func (s *Store) NewCode(ctx context.Context, member string) (*Code, error) {
	var out *Code
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('club-code:' || $1, 0))`, member); err != nil {
			return err
		}
		var today int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM club_camera_codes WHERE member_id = $1 AND created_at > now() - interval '1 day'`,
			member).Scan(&today); err != nil {
			return err
		}
		if today >= CodesPerDay {
			return ErrTooMany
		}
		if _, err := tx.Exec(ctx, `UPDATE club_camera_codes SET expires_at = now()
			WHERE member_id = $1 AND used_at IS NULL AND expires_at > now()`, member); err != nil {
			return err
		}
		for attempt := 0; ; attempt++ {
			c := &Code{Code: newCode()}
			err := tx.QueryRow(ctx, `INSERT INTO club_camera_codes (code, member_id, expires_at)
				VALUES ($1, $2, now() + make_interval(secs => $3))
				ON CONFLICT (code) DO NOTHING RETURNING expires_at`, c.Code, member, CodeTTL.Seconds()).Scan(&c.ExpiresAt)
			if errors.Is(err, pgx.ErrNoRows) && attempt < 3 {
				continue
			}
			out = c
			return err
		}
	})
	return out, err
}

// Linked is a camera a code has just linked.
type Linked struct {
	Member string
	MACKey string
	Name   string
}

// lockCamera takes the camera's transaction lock: linking it, paying it and
// revoking it happen one at a time.
func lockCamera(ctx context.Context, tx pgx.Tx, macKey string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('wallstars-camera:' || $1, 0))`, macKey)
	return err
}

// Claim tries the code a published frame carried: a code that can still
// link one links the frame's camera to the code's member, and is spent. It
// runs after the frame is published (variants), so a frame the wall refused
// links nothing. A camera linked to another member is not moved: the code is
// marked blocked and stays unspent. nil when nothing was linked.
func (s *Store) Claim(ctx context.Context, publicID string) (*Linked, error) {
	var key, code string
	var caption *string
	err := s.DB.QueryRow(ctx, `SELECT mac_key, club_code, caption FROM snapshots
		WHERE public_id = $1 AND club_code IS NOT NULL AND width IS NOT NULL`, publicID).Scan(&key, &code, &caption)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var l *Linked
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if err := lockCamera(ctx, tx, key); err != nil {
			return err
		}
		var member string
		var owner *string
		err := tx.QueryRow(ctx, `SELECT c.member_id, l.member_id FROM club_camera_codes c
			LEFT JOIN camera_links l ON l.mac_key = $2
			WHERE c.code = $1 AND c.used_at IS NULL AND c.expires_at > now()`, code, key).Scan(&member, &owner)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // no such code, or spent, or expired
		}
		if err != nil {
			return err
		}
		if owner != nil && *owner != member {
			_, err := tx.Exec(ctx, `UPDATE club_camera_codes SET blocked_at = coalesce(blocked_at, now()), mac_key = $2 WHERE code = $1`, code, key)
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE club_camera_codes SET used_at = now(), blocked_at = NULL, mac_key = $2 WHERE code = $1`, code, key); err != nil {
			return err
		}
		if owner != nil {
			return nil // already theirs
		}
		if _, err := tx.Exec(ctx, `INSERT INTO camera_links (mac_key, member_id, name, counted_since) VALUES ($1, $2, nullif($3, ''), now())`,
			key, member, deref(caption)); err != nil {
			return err
		}
		l = &Linked{Member: member, MACKey: key, Name: deref(caption)}
		return nil
	})
	return l, err
}

// ClaimPending tries again every code a published frame carried that is
// still waiting: a claim that failed when its frame was published (a lost
// connection, a restart) is not lost with it. The next frame from the camera
// would carry the code again anyway; this does not wait for it.
func (s *Store) ClaimPending(ctx context.Context) ([]Linked, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT DISTINCT ON (s.mac_key) s.public_id FROM snapshots s
		JOIN club_camera_codes c ON c.code = s.club_code
		WHERE s.width IS NOT NULL AND c.used_at IS NULL AND c.blocked_at IS NULL AND c.expires_at > now()
		ORDER BY s.mac_key, s.created_at DESC`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []Linked
	for _, id := range ids {
		l, err := s.Claim(ctx, id)
		if err != nil {
			return out, err
		}
		if l != nil {
			out = append(out, *l)
		}
	}
	return out, nil
}

// Camera is one linked camera as its owner sees it on /club.
type Camera struct {
	Token     string     `json:"token"`
	Name      string     `json:"name"`
	SoC       string     `json:"soc"`
	Sensor    string     `json:"sensor"`
	Firmware  string     `json:"firmware"`
	LinkedAt  time.Time  `json:"linked_at"`
	FirstSeen time.Time  `json:"first_seen"`
	LastFrame *time.Time `json:"last_frame,omitempty"`
	// LastDay is the last UTC day with a published frame: snapshots go after
	// two days, so a silent camera has no LastFrame.
	LastDay string `json:"last_day,omitempty"`
	// Days is qualifying days; WallDays every day with a published frame.
	Days     int `json:"days"`
	WallDays int `json:"wall_days"`
	Stars    int `json:"stars"`
	// Status: counting (not at the bar yet), joined (earning), limit (past
	// MaxCameras), dark (its last day's frames had nothing in them), silent
	// (no frame for SilentDays), revoked.
	Status string `json:"status"`
	// Counts: it holds one of its member's slots.
	Counts bool `json:"counts"`
	// NeedDays and NeedAge: qualifying days and calendar days still missing
	// before the join; NextStar: qualifying days to the next month's star.
	NeedDays int  `json:"need_days"`
	NeedAge  int  `json:"need_age"`
	NextStar int  `json:"next_star"`
	Rare     bool `json:"rare"`
	// Bonus is where the camera's join stands: open (still to be earned),
	// paid, same (another of the member's cameras has it for this chip and
	// sensor, or will first), unknown (the catalogue has no such chip) or max
	// (MaxJoins were paid).
	Bonus     string `json:"bonus"`
	ShowOwner bool   `json:"show_owner"`
	// About is what its owner says of it on its page; AboutHidden is why a
	// maintainer took it off, "" when none did.
	About       About  `json:"about"`
	AboutHidden string `json:"about_hidden,omitempty"`

	macKey     string
	member     string
	since      time.Time  // the later of its first frame and when it began to count
	countedAt  *time.Time // camera_links.counted_since
	counted    bool
	revoked    bool
	lastDay    *time.Time
	lastLit    bool
	milestone  int
	silentDay  *time.Time
	paid       map[string]bool
	joinedPaid bool
	credit     int    // qualifying days its member was paid for before it began to count again
	kindSoC    string // the catalogue's slug for its chip, "" when unknown
	kindSensor string
}

// kind is the hardware a join is paid for.
type kind struct{ soc, sensor string }

func (c *Camera) kind() kind { return kind{c.kindSoC, c.kindSensor} }

// kindOf is the hardware an upload names: the chip as the catalogue has it,
// "" when it has none.
func (s *Store) kindOf(soc, sensor string) kind {
	k := kind{strings.ToLower(soc), strings.ToLower(sensor)}
	if s.SoC != nil && soc != "" {
		k.soc = s.SoC(soc)
	}
	return k
}

// joins is what a member was already paid joins for.
type joins struct {
	n     int
	kinds map[kind]bool
}

// load reads linked cameras with what Settle and /club both need: one
// member's, or everybody's when member is "".
func (s *Store) load(ctx context.Context, member string, now time.Time) ([]*Camera, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT l.mac_key, l.member_id, l.linked_at, l.counted_since, l.show_owner, l.milestone, l.silent_day,
		       c.first_seen, c.days,
		       (SELECT count(*) FROM camera_days d WHERE d.mac_key = l.mac_key AND d.lit AND d.varied
		          AND d.day >= (l.counted_since AT TIME ZONE 'UTC')::date)::int,
		       last.day, coalesce(last.lit, false),
		       EXISTS (SELECT 1 FROM wall_revoked r WHERE r.mac_key = l.mac_key),
		       coalesce(f.caption, l.name), f.soc, f.sensor, f.firmware, f.created_at,
		       l.about, b.id, `+boardName+`,
		       coalesce((SELECT h.reason FROM wall_about_hidden h WHERE h.mac_key = l.mac_key), '')
		FROM camera_links l
		JOIN cameras c ON c.mac_key = l.mac_key
		LEFT JOIN board_models b ON b.id = l.about_board
		LEFT JOIN board_manufacturers mf ON mf.id = b.manufacturer_id
		LEFT JOIN LATERAL (SELECT day, lit FROM camera_days d WHERE d.mac_key = l.mac_key ORDER BY day DESC LIMIT 1) last ON true
		LEFT JOIN LATERAL (SELECT caption, soc, sensor, firmware, created_at FROM snapshots s
			WHERE s.mac_key = l.mac_key AND s.width IS NOT NULL ORDER BY created_at DESC, id DESC LIMIT 1) f ON true
		WHERE $1 = '' OR l.member_id = $1
		ORDER BY l.member_id, l.linked_at, l.mac_key`, member)
	if err != nil {
		return nil, err
	}
	var out []*Camera
	for rows.Next() {
		c := &Camera{paid: map[string]bool{}}
		var caption, soc, sensor, firmware, board, boardName *string
		if err := rows.Scan(&c.macKey, &c.member, &c.LinkedAt, &c.countedAt, &c.ShowOwner, &c.milestone, &c.silentDay,
			&c.FirstSeen, &c.WallDays, &c.Days, &c.lastDay, &c.lastLit, &c.revoked,
			&caption, &soc, &sensor, &firmware, &c.LastFrame,
			&c.About.Text, &board, &boardName, &c.AboutHidden); err != nil {
			rows.Close()
			return nil, err
		}
		c.Name, c.SoC, c.Sensor, c.Firmware = deref(caption), deref(soc), deref(sensor), deref(firmware)
		if c.lastDay != nil {
			c.LastDay = c.lastDay.Format(time.DateOnly)
		}
		c.About.Board = boardOf(board, boardName)
		k := s.kindOf(c.SoC, c.Sensor)
		c.kindSoC, c.kindSensor = k.soc, k.sensor
		c.Token = s.Token(c.macKey)
		c.since = c.FirstSeen
		start := now // not counting yet: no days, no age
		if c.countedAt != nil {
			start = *c.countedAt
		}
		if start.After(c.since) {
			c.since = start
		}
		out = append(out, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// What each camera has been paid, net, and which awards stand.
	paid, err := s.DB.Query(ctx, `
		SELECT mac_key, member_id, reason, sum(points)::int, bool_or(kind = 'revoke') FROM wall_stars
		WHERE mac_key = ANY($1) GROUP BY mac_key, member_id, reason`, macKeys(out))
	if err != nil {
		return nil, err
	}
	byKey := map[string]*Camera{}
	for _, c := range out {
		byKey[c.macKey] = c
	}
	for paid.Next() {
		var key, who, reason string
		var points int
		var revoked bool
		if err := paid.Scan(&key, &who, &reason, &points, &revoked); err != nil {
			paid.Close()
			return nil, err
		}
		c := byKey[key]
		c.paid[reason] = true // once per camera, to whoever it went
		if who == c.member {
			c.Stars += points // what the card shows is what its owner got
		}
		if reason == "join" {
			c.joinedPaid = true
		}
		if reason == "rare" && !revoked {
			c.Rare = true
		}
	}
	paid.Close()
	if err := paid.Err(); err != nil {
		return nil, err
	}
	if err := s.credit(ctx, byKey); err != nil {
		return nil, err
	}
	had, err := s.joinsOf(ctx, members(out))
	if err != nil {
		return nil, err
	}
	s.judge(out, had, now)
	return out, nil
}

// credit gives each camera the days its member was already paid for before
// it began to count again (relinked, or back in a slot it had lost): it goes
// on from its last award rather than earning the ones it has over again.
func (s *Store) credit(ctx context.Context, byKey map[string]*Camera) error {
	rows, err := s.DB.Query(ctx, `
		SELECT l.mac_key, count(*) FILTER (WHERE w.reason LIKE 'month:%')::int
		FROM camera_links l JOIN wall_stars w ON w.mac_key = l.mac_key AND w.member_id = l.member_id
		WHERE w.kind = 'award' AND w.at < l.counted_since AND l.mac_key = ANY($1)
		GROUP BY l.mac_key`, slices.Collect(maps.Keys(byKey)))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var months int
		if err := rows.Scan(&key, &months); err != nil {
			return err
		}
		if c := byKey[key]; c != nil {
			c.credit = JoinDays + months*MonthDays
			c.Days += c.credit
		}
	}
	return rows.Err()
}

// joinsOf is the joins each member was paid and has not had taken back, for
// cameras still linked or not.
func (s *Store) joinsOf(ctx context.Context, members []string) (map[string]*joins, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT w.member_id, coalesce(h.soc, ''), coalesce(h.sensor, '')
		FROM wall_stars w LEFT JOIN wall_join_hardware h ON h.mac_key = w.mac_key
		WHERE w.kind = 'award' AND w.reason = 'join' AND w.member_id = ANY($1)
		  AND NOT EXISTS (SELECT 1 FROM wall_revoked r WHERE r.mac_key = w.mac_key)`, members)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*joins{}
	for rows.Next() {
		var m string
		var k kind
		if err := rows.Scan(&m, &k.soc, &k.sensor); err != nil {
			return nil, err
		}
		if out[m] == nil {
			out[m] = &joins{kinds: map[kind]bool{}}
		}
		out[m].n++
		if s.SoC != nil {
			// As the catalogue names it now: a chip may have been renamed.
			if slug := s.SoC(k.soc); slug != "" {
				k.soc = slug
			}
		}
		if k.soc != "" {
			out[m].kinds[k] = true
		}
	}
	return out, rows.Err()
}

// joined: the camera has met the home page's bar since it was linked.
func (c *Camera) joined(now time.Time) bool {
	return c.credit > 0 || now.Sub(c.since) >= JoinAge && c.Days >= JoinDays
}

// silentFor is how many days ago the camera's last frame was -- or, with no
// day on record, its link.
func (c *Camera) silentFor(now time.Time) int {
	last := day(c.LinkedAt)
	if c.lastDay != nil {
		last = *c.lastDay
	}
	return int(day(now).Sub(last) / (24 * time.Hour))
}

// released: silent for so long that it holds no slot.
func (c *Camera) released(now time.Time) bool { return c.silentFor(now) >= ReleaseDays }

// judge decides which cameras count, what each one's status is and which
// joins are still to be paid. The list is ordered by member, then by when
// each camera was linked; had is the joins each member was already paid.
func (s *Store) judge(cams []*Camera, had map[string]*joins, now time.Time) {
	// The cameras that hold a slot keep it; what is left goes to the others.
	// So one back after giving its slot up does not take it from the camera
	// that has it now.
	counted := map[string]int{}
	for _, holding := range []bool{true, false} {
		for _, c := range cams {
			if (c.countedAt != nil) == holding && !c.revoked && !c.released(now) && counted[c.member] < MaxCameras {
				counted[c.member]++
				c.counted, c.Counts = true, true
			}
		}
	}
	for _, c := range cams {
		joined := c.joined(now)
		if !joined {
			c.NeedDays = max(0, JoinDays-c.Days)
			c.NeedAge = max(0, int((JoinAge-now.Sub(c.since)+24*time.Hour-1)/(24*time.Hour)))
		} else {
			c.NextStar = MonthDays - (c.Days-JoinDays)%MonthDays
		}
		switch {
		case c.revoked:
			c.Status = "revoked"
		case !c.counted && !c.released(now):
			c.Status = "limit"
		case c.lastDay == nil || c.silentFor(now) >= SilentDays:
			c.Status = "silent"
		case !c.lastLit:
			c.Status = "dark"
		case joined:
			c.Status = "joined"
		default:
			c.Status = "counting"
		}
	}
	judgeBonus(cams, had)
}

// judgeBonus says which cameras' joins are still to be paid: one for each
// chip and sensor of a member's, to the camera nearest to earning it, the
// earlier linked first.
func judgeBonus(cams []*Camera, had map[string]*joins) {
	order := slices.Clone(cams)
	slices.SortStableFunc(order, func(a, b *Camera) int {
		return cmp.Compare(max(a.NeedDays, a.NeedAge), max(b.NeedDays, b.NeedAge))
	})
	for _, c := range order {
		h := had[c.member]
		if h == nil {
			h = &joins{kinds: map[kind]bool{}}
			had[c.member] = h
		}
		switch {
		case c.joinedPaid:
			c.Bonus = "paid"
		case c.kindSoC == "":
			c.Bonus = "unknown"
		case h.kinds[c.kind()]:
			c.Bonus = "same"
		case h.n >= MaxJoins:
			c.Bonus = "max"
		default:
			c.Bonus = "open"
			if c.counted {
				h.n++
				h.kinds[c.kind()] = true
			}
		}
	}
}

// Cameras is the member's linked cameras, as /club lists them.
func (s *Store) Cameras(ctx context.Context, member string, now time.Time) ([]*Camera, error) {
	cams, err := s.load(ctx, member, now)
	if cams == nil {
		cams = []*Camera{}
	}
	return cams, err
}

// byToken is one of the member's cameras' key, by its public name.
func (s *Store) byToken(ctx context.Context, member, token string) (string, error) {
	rows, err := s.DB.Query(ctx, `SELECT mac_key FROM camera_links WHERE member_id = $1`, member)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return "", err
		}
		if s.Token(key) == token {
			return key, nil
		}
	}
	return "", rows.Err()
}

// Unlink removes one of the member's cameras. false when it is not theirs.
func (s *Store) Unlink(ctx context.Context, member, token string) (bool, error) {
	key, err := s.byToken(ctx, member, token)
	if err != nil || key == "" {
		return false, err
	}
	_, err = s.DB.Exec(ctx, `DELETE FROM camera_links WHERE mac_key = $1 AND member_id = $2`, key, member)
	if err == nil {
		err = s.unblock(ctx, key)
	}
	return err == nil, err
}

// unblock lets the codes a freed camera sent and was refused link it now:
// the sweep (ClaimPending) tries them without waiting for its next frame.
func (s *Store) unblock(ctx context.Context, macKey string) error {
	_, err := s.DB.Exec(ctx, `UPDATE club_camera_codes SET blocked_at = NULL
		WHERE mac_key = $1 AND used_at IS NULL AND blocked_at IS NOT NULL`, macKey)
	return err
}

// ShowOwner puts the member's name on the camera's wall page, or takes it off.
func (s *Store) ShowOwner(ctx context.Context, member, token string, show bool) (bool, error) {
	key, err := s.byToken(ctx, member, token)
	if err != nil || key == "" {
		return false, err
	}
	_, err = s.DB.Exec(ctx, `UPDATE camera_links SET show_owner = $3 WHERE mac_key = $1 AND member_id = $2`, key, member, show)
	return err == nil, err
}

// StarsOf is the member's Open Wall stars, net.
func (s *Store) StarsOf(ctx context.Context, member string) (int, error) {
	var n int
	err := s.DB.QueryRow(ctx, `SELECT coalesce(sum(points), 0) FROM wall_stars WHERE member_id = $1`, member).Scan(&n)
	return n, err
}

// SetListed puts the member on the leaderboard, or takes them off.
func (s *Store) SetListed(ctx context.Context, member string, listed bool) error {
	_, err := s.DB.Exec(ctx, `UPDATE club_members SET listed = $2 WHERE id = $1`, member, listed)
	return err
}

// Listed says whether the member is on the leaderboard.
func (s *Store) Listed(ctx context.Context, member string) (bool, error) {
	var listed bool
	err := s.DB.QueryRow(ctx, `SELECT listed FROM club_members WHERE id = $1`, member).Scan(&listed)
	return listed, err
}

// Leader is one row of the public leaderboard.
type Leader struct {
	Rank    int    `json:"rank"`
	Name    string `json:"name"`
	Reports int    `json:"reports"`
	Wall    int    `json:"wall"`
	Crashes int    `json:"crashes"`
	Stars   int    `json:"stars"`
	You     bool   `json:"you,omitempty"`
}

// LeaderboardSize is how many rows the leaderboard shows.
const LeaderboardSize = 100

// Leaderboard ranks the members who have not opted out by their stars from
// every ledger -- reports, the wall, crashes -- since a moment (the zero time
// for all of them). Members with no stars in the period are left out. you marks the asking member's row.
func (s *Store) Leaderboard(ctx context.Context, since time.Time, you string) ([]Leader, error) {
	rows, err := s.DB.Query(ctx, `
		WITH ledger AS (
			SELECT member_id, points, 0 AS wall, 0 AS crash FROM report_stars WHERE at >= $1
			UNION ALL
			SELECT member_id, points, points, 0 FROM wall_stars WHERE at >= $1
			UNION ALL
			SELECT member_id, points, 0, points FROM crash_stars WHERE at >= $1
		)
		SELECT m.id, m.name, (sum(l.points) - sum(l.wall) - sum(l.crash))::int, sum(l.wall)::int, sum(l.crash)::int,
		       sum(l.points)::int
		FROM ledger l JOIN club_members m ON m.id = l.member_id
		WHERE m.listed
		GROUP BY m.id, m.name
		HAVING sum(l.points) > 0
		ORDER BY sum(l.points) DESC, min(m.created_at), m.id
		LIMIT $2`, since, LeaderboardSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Leader{}
	for rows.Next() {
		var id string
		var l Leader
		if err := rows.Scan(&id, &l.Name, &l.Reports, &l.Wall, &l.Crashes, &l.Stars); err != nil {
			return nil, err
		}
		l.Rank, l.You = len(out)+1, id == you
		out = append(out, l)
	}
	return out, rows.Err()
}

// Totals is how many take part in the club, for the line over the
// leaderboard: aggregates only, and members who opted out of the leaderboard
// are counted too, since counting one does not list them. Reporters is
// internal/reports' to count.
type Totals struct {
	Members   int `json:"members"`
	Reporters int `json:"reporters"`
	Cameras   int `json:"cameras"`
}

// Totals counts since a moment (the zero time for all of them) the members
// who joined and the cameras -- all time, those linked to the wall and not
// found faked; over a period, those that earned stars in it.
func (s *Store) Totals(ctx context.Context, since time.Time) (Totals, error) {
	cameras := `SELECT count(*) FROM camera_links cl
		WHERE NOT EXISTS (SELECT 1 FROM wall_revoked w WHERE w.mac_key = cl.mac_key)`
	if !since.IsZero() {
		cameras = `SELECT count(DISTINCT ws.mac_key) FROM wall_stars ws
			WHERE ws.kind = 'award' AND ws.at >= $1
			  AND NOT EXISTS (SELECT 1 FROM wall_revoked w WHERE w.mac_key = ws.mac_key)`
	}
	var n Totals
	err := s.DB.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM club_members WHERE created_at >= $1)::int, (`+cameras+`)::int`,
		since).Scan(&n.Members, &n.Cameras)
	return n, err
}

// Owner is who a camera's wall page credits, when they chose to be.
type Owner struct {
	Name  string `json:"name"`
	Stars int    `json:"stars"`
	Days  int    `json:"days"`
}

// OwnerOf is the credit for a camera, nil when its owner did not ask for it
// or it was found faked.
func (s *Store) OwnerOf(ctx context.Context, macKey string) (*Owner, error) {
	o := &Owner{}
	err := s.DB.QueryRow(ctx, `
		SELECT m.name, c.days,
		       (SELECT coalesce(sum(points), 0) FROM report_stars WHERE member_id = m.id)
		     + (SELECT coalesce(sum(points), 0) FROM wall_stars WHERE member_id = m.id)
		     + (SELECT coalesce(sum(points), 0) FROM crash_stars WHERE member_id = m.id)
		FROM camera_links l JOIN club_members m ON m.id = l.member_id JOIN cameras c ON c.mac_key = l.mac_key
		WHERE l.mac_key = $1 AND l.show_owner
		  AND NOT EXISTS (SELECT 1 FROM wall_revoked r WHERE r.mac_key = l.mac_key)`, macKey).Scan(&o.Name, &o.Days, &o.Stars)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return o, err
}

// Revoke marks a camera faked by its public name or its MAC: it earns
// nothing more and every award it was paid is taken back, from whoever it
// was paid to. It returns the stars taken back.
func (s *Store) Revoke(ctx context.Context, camera, reason string) (int, error) {
	key, err := s.keyOf(ctx, camera)
	if err != nil {
		return 0, err
	}
	var taken int
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if err := lockCamera(ctx, tx, key); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO wall_revoked (mac_key, reason) VALUES ($1, $2) ON CONFLICT DO NOTHING`, key, reason); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `WITH back AS (
				INSERT INTO wall_stars (member_id, mac_key, kind, reason, points)
				SELECT member_id, mac_key, 'revoke', reason, -points FROM wall_stars
				WHERE mac_key = $1 AND kind = 'award'
				ON CONFLICT DO NOTHING RETURNING points
			) SELECT coalesce(-sum(points), 0)::int FROM back`, key).Scan(&taken)
	})
	return taken, err
}

// ForceUnlink is a maintainer unlinking a camera, by its public name or MAC,
// for an owner whose camera someone else linked first. What it earned stays
// with whoever it was paid to. It reports whether there was a link.
func (s *Store) ForceUnlink(ctx context.Context, camera string) (bool, error) {
	key, err := s.keyOf(ctx, camera)
	if err != nil {
		return false, err
	}
	tag, err := s.DB.Exec(ctx, `DELETE FROM camera_links WHERE mac_key = $1`, key)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, s.unblock(ctx, key)
}

// keyOf is a camera's key from its public name (16 hex characters) or a MAC.
func (s *Store) keyOf(ctx context.Context, camera string) (string, error) {
	key := snapshots.MACKey(camera)
	if len(camera) == 16 && !strings.ContainsAny(camera, ":-") {
		var err error
		if key, err = s.keyOfToken(ctx, camera); err != nil {
			return "", err
		}
	}
	if key == "" {
		return "", errors.New("no camera has that name or MAC")
	}
	return key, nil
}

// keyOfToken finds a camera by its public name among those that ever sent a
// frame the wall kept a day of.
func (s *Store) keyOfToken(ctx context.Context, token string) (string, error) {
	rows, err := s.DB.Query(ctx, `SELECT mac_key FROM cameras`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return "", err
		}
		if s.Token(key) == token {
			return key, nil
		}
	}
	return "", rows.Err()
}

func members(cams []*Camera) []string {
	out := make([]string, len(cams))
	for i, c := range cams {
		out[i] = c.member
	}
	return out
}

func macKeys(cams []*Camera) []string {
	out := make([]string, len(cams))
	for i, c := range cams {
		out[i] = c.macKey
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func day(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// monthReason is the ledger's reason for the n-th month's star.
func monthReason(n int) string { return "month:" + strconv.Itoa(n) }
