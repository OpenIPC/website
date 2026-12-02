package boards

import (
	"bytes"
	"compress/gzip"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/singleflight"
)

// Channel is what every write to the catalogue's tables notifies
// (migration 062's triggers), once per transaction, at commit.
const Channel = "boards"

// maxCached bounds the answers kept: the three trees are about 6 MB each
// before gzip, and anything a query string can vary is kept too, so past the
// bound the lot is dropped and refilled from what is asked next.
const maxCached = 96 << 20

// Cache keeps what the board API answers in memory between changes to the
// catalogue: its revision (the ETag's), each answer encoded and gzipped, and
// every line of text the search reads. Nothing is re-read on a timer: it
// LISTENs on Channel and forgets everything on a notification, and while it
// is not listening it keeps nothing, so the API reads PostgreSQL as it would
// without it.
type Cache struct {
	Pool *pgxpool.Pool
	Log  *slog.Logger
	// Warm, when set, is run after each change, so the first reader after it
	// does not wait for the tree to be built.
	Warm func(context.Context)

	mu      sync.Mutex
	live    bool   // LISTENing: what is kept is current
	gen     uint64 // moved by every change and every loss of the connection
	rev     string // "" until read in this generation
	answers map[string]*answer
	size    int
	lines   []textFile
	flight  singleflight.Group
}

// answer is one response as it is sent, plain and gzipped.
type answer struct {
	status int
	plain  []byte
	gz     []byte
}

// textFile is one text artifact the search reads, in the catalogue's order.
type textFile struct {
	hit   hitJSON // everything but Line and Text
	kind  string
	lower string // the whole content, lowered: the test before the lines are split
	body  string
}

func (c *Cache) snapshot() (uint64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen, c.live
}

// forget drops everything kept, and stops keeping anything until live again.
func (c *Cache) forget(live bool) {
	c.mu.Lock()
	c.gen++
	c.live = live
	c.rev, c.answers, c.size, c.lines = "", nil, 0, nil
	c.mu.Unlock()
}

// revision returns the catalogue's revision, read once per change.
func (c *Cache) revision(read func() (string, error)) (string, error) {
	gen, live := c.snapshot()
	if !live {
		return read()
	}
	c.mu.Lock()
	rev := c.rev
	c.mu.Unlock()
	if rev != "" {
		return rev, nil
	}
	v, err, _ := c.flight.Do("rev", func() (any, error) { return read() })
	if err != nil {
		return "", err
	}
	rev = v.(string)
	c.mu.Lock()
	if c.gen == gen {
		c.rev = rev
	}
	c.mu.Unlock()
	return rev, nil
}

// answer returns the kept answer for key, or makes it once however many ask.
func (c *Cache) answer(key string, make func() (*answer, error)) (*answer, error) {
	gen, live := c.snapshot()
	if !live {
		return make()
	}
	c.mu.Lock()
	a := c.answers[key]
	c.mu.Unlock()
	if a != nil {
		return a, nil
	}
	v, err, _ := c.flight.Do("a\x00"+key, func() (any, error) {
		a, err := make()
		if err != nil {
			return nil, err
		}
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		_, _ = zw.Write(a.plain)
		_ = zw.Close()
		a.gz = buf.Bytes()
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.gen == gen {
			n := len(a.plain) + len(a.gz)
			if c.size+n > maxCached {
				c.answers, c.size = nil, 0
			}
			if c.answers == nil {
				c.answers = map[string]*answer{}
			}
			c.answers[key] = a
			c.size += n
		}
		return a, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*answer), nil
}

// search is Search over the lines kept in memory.
func (c *Cache) search(ctx context.Context, q string, kinds []string, soc string) ([]hitJSON, bool, error) {
	gen, live := c.snapshot()
	if !live {
		return Search(ctx, c.Pool, q, kinds, soc)
	}
	c.mu.Lock()
	files := c.lines
	c.mu.Unlock()
	if files == nil {
		v, err, _ := c.flight.Do("lines", func() (any, error) {
			files, err := loadText(context.WithoutCancel(ctx), c.Pool)
			if err != nil {
				return nil, err
			}
			c.mu.Lock()
			if c.gen == gen {
				c.lines = files
			}
			c.mu.Unlock()
			return files, nil
		})
		if err != nil {
			return nil, false, err
		}
		files = v.([]textFile)
	}
	hits, truncated := searchText(files, q, kinds, soc)
	return hits, truncated, nil
}

// loadText reads every text artifact the search covers, in the order its
// answers are listed.
func loadText(ctx context.Context, db *pgxpool.Pool) ([]textFile, error) {
	rows, err := db.Query(ctx, `
		SELECT a.kind::text, a.name, a.path, a.content, u.id, m.id, m.model, m.soc, m.family, f.id, f.name
		FROM board_artifacts a
		JOIN board_units u ON u.id = a.unit_id
		JOIN board_models m ON m.id = u.model_id
		JOIN board_manufacturers f ON f.id = m.manufacturer_id
		WHERE a.content IS NOT NULL AND a.kind::text = ANY($1)
		ORDER BY f.position, m.position, u.position, a.position`, SearchKinds)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := []textFile{}
	for rows.Next() {
		var t textFile
		var p string
		h := &t.hit
		if err := rows.Scan(&t.kind, &h.Name, &p, &t.body, &h.UnitID, &h.ModelID, &h.Model, &h.SoC, &h.Family, &h.ManufacturerID, &h.ManufacturerName); err != nil {
			return nil, err
		}
		h.Kind, h.URL = t.kind, FilesPrefix+p
		t.lower = strings.ToLower(t.body)
		files = append(files, t)
	}
	return files, rows.Err()
}

// searchText answers as Search does: the lines containing q in any case, at
// most MaxHits of them, numbered from 1.
func searchText(files []textFile, q string, kinds []string, soc string) ([]hitJSON, bool) {
	lq := strings.ToLower(q)
	hits := []hitJSON{}
	for i := range files {
		t := &files[i]
		if !contains(kinds, t.kind) || (soc != "" && (t.hit.SoC == nil || *t.hit.SoC != soc)) || !strings.Contains(t.lower, lq) {
			continue
		}
		for n, line := range strings.Split(t.body, "\n") {
			if !strings.Contains(strings.ToLower(line), lq) {
				continue
			}
			if len(hits) == MaxHits {
				return hits, true
			}
			h := t.hit
			h.Line, h.Text = n+1, strings.TrimRight(line, "\r")
			hits = append(hits, h)
		}
	}
	return hits, false
}

// Run follows the catalogue's notifications until ctx ends. A lost
// connection drops everything kept until it is back, because a change made
// while it was down sent a notification nobody heard.
func (c *Cache) Run(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		err := c.listen(ctx)
		c.forget(false)
		if ctx.Err() != nil {
			return
		}
		c.Log.Warn("boards: notifications lost, reconnecting", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, time.Minute)
	}
}

func (c *Cache) listen(ctx context.Context) error {
	conn, err := c.Pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "LISTEN "+Channel); err != nil {
		return err
	}
	c.forget(true)
	c.warm(ctx)
	for {
		if _, err := conn.Conn().WaitForNotification(ctx); err != nil {
			return err
		}
		// A run of changes (an import, a vendor's push) is one reload: what
		// else arrives within the second is taken with it.
		for {
			wait, cancel := context.WithTimeout(ctx, time.Second)
			_, err := conn.Conn().WaitForNotification(wait)
			cancel()
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				break
			}
		}
		c.forget(true)
		c.warm(ctx)
	}
}

func (c *Cache) warm(ctx context.Context) {
	if c.Warm != nil {
		go c.Warm(ctx)
	}
}

// Warm builds what the catalogue's page asks for first -- the whole tree in
// each language, as the page's own address names it, and the search's lines
// -- so the first reader after a change does not wait for them.
func (a *API) Warm(ctx context.Context) {
	if a.Cache == nil {
		return
	}
	if _, _, err := a.Cache.search(ctx, "\x00\x00\x00", SearchKinds, ""); err != nil {
		a.Log.Warn("boards: search lines not loaded", "err", err)
	}
	for _, l := range Locales {
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/boards?locale="+l, nil)
		if err != nil {
			return
		}
		w := &discard{h: http.Header{}}
		a.tree(w, r)
		if w.status != http.StatusOK {
			a.Log.Warn("boards: tree not warmed", "locale", l, "status", w.status)
		}
	}
}

// discard is a ResponseWriter that keeps nothing but the status.
type discard struct {
	h      http.Header
	status int
}

func (d *discard) Header() http.Header         { return d.h }
func (d *discard) Write(b []byte) (int, error) { return len(b), nil }
func (d *discard) WriteHeader(s int)           { d.status = s }
