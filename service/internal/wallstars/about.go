package wallstars

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// MaxAbout is how many characters a camera's text may have.
const MaxAbout = 1000

// Why a text or a board is refused.
var (
	ErrAboutTooLong = errors.New("the text is over 1000 characters")
	ErrAboutLink    = errors.New("links go only to https://openipc.org, https://openipc.ru and https://github.com/OpenIPC")
	ErrAboutBoard   = errors.New("the catalogue has no such board")
)

// About is what a camera's page says of it, in its owner's words.
type About struct {
	Text  string `json:"text,omitempty"`
	Board *Board `json:"board,omitempty"`
}

// Board is a board of the catalogue: its page's id and what to call it.
type Board struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

var (
	aboutLink  = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://\S*|\bwww\.\S*`)
	blankLines = regexp.MustCompile(`\n{3,}`)
)

// cleanAbout is a text as it is kept: lines and nothing else that controls
// how it is laid out, and no link but to the project's own pages.
func cleanAbout(text string) (string, error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case unicode.IsSpace(r), r == '\ufeff':
			return ' ' // a link ends at any of them in a browser, and only at ASCII's here
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, ""))
	text = strings.TrimSpace(blankLines.ReplaceAllString(text, "\n\n"))
	if utf8.RuneCountInString(text) > MaxAbout {
		return "", ErrAboutTooLong
	}
	for _, l := range aboutLink.FindAllString(text, -1) {
		if !ownLink(l) {
			return "", ErrAboutLink
		}
	}
	return text, nil
}

// ownLink: the project's site or its GitHub. The page makes the same choice
// again before it links anything (frontend/apps/site/src/lib/own-links.ts).
func ownLink(link string) bool {
	u, err := url.Parse(strings.TrimRight(link, `.,;:!?)]}'"»`))
	if err != nil || u.Scheme != "https" || u.User != nil || strings.Contains(link, `\`) {
		return false
	}
	// A browser resolves dots before it asks, so they could leave the path.
	if parts := strings.Split(u.Path, "/"); slices.Contains(parts, "..") || slices.Contains(parts, ".") {
		return false
	}
	switch strings.ToLower(u.Host) {
	case "openipc.org", "openipc.ru":
		return true
	case "github.com":
		p := strings.ToLower(u.Path)
		return p == "/openipc" || strings.HasPrefix(p, "/openipc/")
	}
	return false
}

// boardName is what a board is called: its maker and the code printed on it.
// A code the importer made up for a page that prints none is no name
// (frontend/apps/site/src/lib/boards/model.ts, printedCode).
const boardName = `trim(concat_ws(' ', mf.name, regexp_replace(b.model, '^XM-(EN|ZH)-[0-9]+$', '', 'i')))`

// aboutShown is the condition for a link's text and board to be public.
const aboutShown = `NOT EXISTS (SELECT 1 FROM wall_about_hidden h WHERE h.mac_key = l.mac_key)
	AND NOT EXISTS (SELECT 1 FROM wall_revoked r WHERE r.mac_key = l.mac_key)`

// SetAbout replaces what the member says about their camera; an empty text
// and no board say nothing. false when the camera is not theirs.
func (s *Store) SetAbout(ctx context.Context, member, token, text, board string) (bool, error) {
	text, err := cleanAbout(text)
	if err != nil {
		return false, err
	}
	key, err := s.byToken(ctx, member, token)
	if err != nil || key == "" {
		return false, err
	}
	if board != "" {
		var known bool
		if err := s.DB.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM board_models WHERE id = $1)`, board).Scan(&known); err != nil {
			return false, err
		}
		if !known {
			return false, ErrAboutBoard
		}
	}
	tag, err := s.DB.Exec(ctx, `UPDATE camera_links SET about = $3, about_board = nullif($4, '') WHERE mac_key = $1 AND member_id = $2`,
		key, member, text, board)
	return tag.RowsAffected() == 1, err
}

// AboutOf is what a camera's page says of it, nil when there is nothing, a
// maintainer hid it, or the camera was found faked.
func (s *Store) AboutOf(ctx context.Context, macKey string) (*About, error) {
	a := &About{}
	var id, name *string
	err := s.DB.QueryRow(ctx, `
		SELECT l.about, b.id, `+boardName+`
		FROM camera_links l
		LEFT JOIN board_models b ON b.id = l.about_board
		LEFT JOIN board_manufacturers mf ON mf.id = b.manufacturer_id
		WHERE l.mac_key = $1 AND `+aboutShown, macKey).Scan(&a.Text, &id, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a.Board = boardOf(id, name)
	if a.Text == "" && a.Board == nil {
		return nil, nil
	}
	return a, nil
}

// OnBoard is the cameras whose owners say they are this board and that sent
// a picture in the last days, by public name, the longest linked first.
func (s *Store) OnBoard(ctx context.Context, board string, limit int) ([]string, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT l.mac_key FROM camera_links l
		JOIN board_models b ON b.id = l.about_board
		WHERE b.id = $1 AND `+aboutShown+`
		  AND EXISTS (SELECT 1 FROM camera_days d WHERE d.mac_key = l.mac_key AND d.day >= (now() AT TIME ZONE 'UTC')::date - 2)
		ORDER BY l.linked_at LIMIT $2`, board, limit)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	for i, k := range keys {
		keys[i] = s.Token(k)
	}
	return keys, err
}

func boardOf(id, name *string) *Board {
	if id == nil {
		return nil
	}
	return &Board{ID: *id, Name: deref(name)}
}

// HideAbout takes a camera's text off its page, or with no reason puts it
// back. The camera is named by its public name or its MAC.
func (s *Store) HideAbout(ctx context.Context, camera, reason string) error {
	key, err := s.keyOf(ctx, camera)
	if err != nil {
		return err
	}
	if reason == "" {
		_, err = s.DB.Exec(ctx, `DELETE FROM wall_about_hidden WHERE mac_key = $1`, key)
		return err
	}
	_, err = s.DB.Exec(ctx, `INSERT INTO wall_about_hidden (mac_key, reason) VALUES ($1, $2)
		ON CONFLICT (mac_key) DO UPDATE SET at = now(), reason = excluded.reason`, key, reason)
	return err
}
