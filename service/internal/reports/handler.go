package reports

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/OpenIPC/website/service/internal/boards"
	"github.com/OpenIPC/website/service/internal/httpx"
)

// Limits on one upload.
const (
	DailyPerClient = 10 // reports per client address per day
	maxFiles       = 24
	maxPhoto       = 20 << 20
	maxText        = 4 << 20
	maxDocument    = 20 << 20
	// maxFirmware: one file of a vendor's stock firmware, an update
	// archive or one image of it (#600).
	maxFirmware = 128 << 20
	maxField       = 4000
	// UploadIdle: how long an upload may go without a byte arriving.
	UploadIdle = 60 * time.Second
)

// API is the reports' addresses on the web role.
type API struct {
	DB    *pgxpool.Pool
	Files *Files
	// AccelPrefix is nginx's internal location aliasing Files.Root.
	AccelPrefix string
	Log         *slog.Logger
	Now         func() time.Time
	// SoC maps a SoC as written to the catalogue's slug (Store.SoC).
	SoC func(string) string
}

func (a *API) Handlers() map[string]http.Handler {
	return map[string]http.Handler{
		"POST /api/v1/reports":                      http.HandlerFunc(a.upload),
		"GET /api/v1/reports":                       http.HandlerFunc(a.forModel),
		"GET /api/v1/reports/{id}":                  http.HandlerFunc(a.view),
		"GET /api/v1/reports/{id}/files/{position}": http.HandlerFunc(a.file),
		"POST /api/v1/boards/identify":              http.HandlerFunc(a.identify),
	}
}

func (a *API) store() *Store { return &Store{DB: a.DB, SoC: a.SoC, Files: a.Files} }

// Store is the reports' rows, for the club's pages.
func (a *API) Store() *Store { return a.store() }

func (a *API) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// part is one received file before it is kept.
type part struct {
	kind, name, mime string
	in               *Incoming
}

// received is an upload read off the wire.
type received struct {
	yaml   string
	backup *Incoming
	parts  []part
	fields map[string]string
	// removes: the positions an edit takes out (Edit).
	removes []int
	discard func()
}

var textKinds = map[string]bool{"boot_log": true, "uboot_env": true, "note": true}
var fileKinds = map[string]int64{"photo": maxPhoto, "boot_log": maxText, "uboot_env": maxText, "note": maxText, "document": maxDocument,
	"firmware": maxFirmware}

// upload is POST /api/v1/reports. The body is multipart -- a yaml part (or
// field), an optional backup, any of photo, boot_log, uboot_env, note,
// document and firmware, and the fields consent, channel, tool and note -- or, for
// `ipctool | curl --data-binary @- .../api/v1/reports`, ipctool's output as
// the whole body.
func (a *API) upload(w http.ResponseWriter, r *http.Request) {
	a.Submit(w, r, "")
}

// Submit is an upload, from ipctool, an AI agent or the site's send form
// (POST /api/v1/club/reports, member set when the sender is signed in).
// A send from the form or an agent that names a catalogue board (the field
// model) needs no ipctool output: a boot log or a photo of a known board is a report too, and so is
// a flash dump read with a programmer rather than ipctool. So is a camera
// the catalogue does not have, proposed by its maker and marking (the
// fields maker, board and soc) with at least one photo of it. So is an
// answer to a report waiting for review (the field answers, its id): what
// its receipt's form sends when the reviewer asked for a photo of the
// marking, which a sender who cannot name the board can still take.
func (a *API) Submit(w http.ResponseWriter, r *http.Request, member string) {
	ctx := r.Context()
	st := a.store()
	key, err := st.Key(ctx)
	if err != nil {
		a.fail(w, "the report key", err)
		return
	}
	client := Keyed(key, "client", httpx.ClientIP(r))
	n, err := st.UploadsSince(ctx, client, a.now().Add(-24*time.Hour))
	if err != nil {
		a.fail(w, "the daily count", err)
		return
	}
	if n >= DailyPerClient {
		w.Header().Set("Retry-After", "3600")
		a.refuse(w, http.StatusTooManyRequests, fmt.Sprintf("%d reports a day from one address is the limit; send the rest tomorrow", DailyPerClient))
		return
	}

	// A backup takes as long as it keeps arriving, not the server's 60 s.
	httpx.KeepReading(w, r, UploadIdle)
	in, status, err := a.read(r, false)
	if in != nil {
		defer in.discard()
	}
	if err != nil {
		a.refuse(w, status, err.Error())
		return
	}
	if len(in.fields["tool"]) > 200 {
		a.refuse(w, http.StatusBadRequest, "tool: at most 200 characters, a name and a version")
		return
	}
	channel := orDefault(in.fields["channel"], "ipctool")
	if channel != "ipctool" && channel != "agent" && channel != "web" {
		a.refuse(w, http.StatusBadRequest, "channel is ipctool, agent or web")
		return
	}

	// A Club code, in the note or the club field, makes the report a
	// member's; it is cut out of the note before anything is stored, and a
	// code that cannot be used is refused before the files are kept, with
	// what to do -- ipctool prints the reason.
	code, err := takeCode(in.fields)
	if err != nil {
		a.refuse(w, http.StatusBadRequest, err.Error()+"; copy it from "+clubURL(r)+" or send without it")
		return
	}
	if code != "" {
		live, err := st.CodeLive(ctx, code)
		if err != nil {
			a.fail(w, "the club code", err)
			return
		}
		if !live {
			wall, err := st.IsWallCode(ctx, code)
			if err != nil {
				a.fail(w, "the club code", err)
				return
			}
			if wall {
				a.refuse(w, http.StatusBadRequest, code+": "+ErrWallCode.Error()+"; take a report's code with \"Send ipctool's report from a camera\" at "+clubURL(r)+" or send without it")
				return
			}
			a.refuse(w, http.StatusBadRequest, code+": "+ErrBadCode.Error()+"; take a new one at "+clubURL(r)+" or send without it")
			return
		}
	}

	answers := strings.ToLower(in.fields["answers"])
	if answers != "" {
		// What ipctool sends is what it reads; an answer is the receipt's
		// form's, or an agent's acting for the sender.
		if channel == "ipctool" {
			a.refuse(w, http.StatusBadRequest, "answers is the receipt's form's and an agent's field: channel web or agent")
			return
		}
		if !reportID.MatchString(answers) {
			a.refuse(w, http.StatusBadRequest, "answers: the id of the report this one answers, r-xxxxxxxx")
			return
		}
		answered, err := st.Status(ctx, answers)
		if err != nil && !errors.Is(err, ErrNotFound) {
			a.fail(w, "the report answered", err)
			return
		}
		if err != nil || !Waiting(answered.State) {
			a.refuse(w, http.StatusBadRequest, "answers: no report waiting for review has the id "+answers)
			return
		}
	}

	model := in.fields["model"]
	prop, err := proposalOf(in, channel, model)
	if err != nil {
		a.refuse(w, http.StatusBadRequest, err.Error())
		return
	}
	if model != "" {
		// The send form names a board, and so may an agent acting for the
		// owner (agents.md); ipctool reports what it reads, not a choice.
		if channel == "ipctool" {
			a.refuse(w, http.StatusBadRequest, "model is the send form's and an agent's field: channel web or agent")
			return
		}
		known, err := st.ModelExists(ctx, model)
		if err != nil {
			a.fail(w, "the board", err)
			return
		}
		if !known {
			a.refuse(w, http.StatusBadRequest, "model: the catalogue has no board "+model)
			return
		}
	}

	// A backup carries the YAML it was taken with; alone, it is the report.
	// For a named board, or a camera the sender proposes, a whole flash
	// image read with a programmer is one too: the bytes as they are, a
	// power of two from 1 MB. ipctool cannot always run -- a U-Boot behind a
	// password, a firmware with no shell -- and a programmer reads the chip
	// regardless.
	var backup Backup
	raw := false
	if in.backup != nil {
		f, err := in.backup.Open()
		if err == nil {
			backup, err = ReadBackup(f)
		}
		if err != nil && (model != "" || prop != nil) && flashImage(in.backup.Bytes) {
			raw, err = true, nil
		}
		if err != nil && channel != "ipctool" && model == "" && prop == nil && flashImage(in.backup.Bytes) {
			// Most likely a whole chip read without ipctool, sent without the
			// board it came from: say how to send it rather than how it fails
			// to parse as ipctool's format.
			a.refuse(w, http.StatusBadRequest, "backup: not ipctool's backup format; "+
				"a whole flash image read another way is a report when it names its board: "+
				"model=<board id> from https://openipc.org/cameras/boards, "+
				"or maker, board and a photo for a camera the catalogue does not have")
			return
		}
		if err != nil && archiveDump(in.backup) {
			// A flash read partition by partition -- an eMMC camera's, which
			// ipctool's backup cannot take -- or a maker's archive, neither
			// ipctool's format nor a whole chip: say where it goes instead of
			// how the parse failed.
			a.refuse(w, http.StatusBadRequest, "backup: an archive, not ipctool's backup format: "+
				"a flash read partition by partition -- an eMMC camera's dump, which ipctool's backup cannot take -- "+
				"goes as firmware files, the archive as downloaded or one image per partition; "+
				"a whole chip read at once is a report when it names its board "+
				"(model=<board id>, or maker, board and a photo)")
			return
		}
		if err != nil {
			a.refuse(w, http.StatusBadRequest, "backup: "+err.Error())
			return
		}
		if raw {
			// the image says nothing about itself; the board is the sender's word,
			// named or proposed
		} else if in.yaml == "" {
			in.yaml = backup.YAML
		} else if Clean(in.yaml) != Clean(backup.YAML) {
			a.refuse(w, http.StatusBadRequest, "the backup was taken with other ipctool output than the yaml sent with it")
			return
		}
	}
	var doc string
	var facts Facts
	if in.yaml != "" || model == "" && prop == nil && answers == "" {
		doc, facts, err = Parse(in.yaml)
		if err != nil {
			a.refuse(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if doc == "" && in.backup == nil && len(in.parts) == 0 && in.fields["note"] == "" {
		a.refuse(w, http.StatusBadRequest, "nothing to send: add a file, a photo or a note")
		return
	}
	consent := "none"
	if in.backup != nil {
		consent = orDefault(in.fields["consent"], "private")
		if consent != "private" && consent != "public" {
			a.refuse(w, http.StatusBadRequest, "consent is private (OpenIPC's maintainers only) or public (published with the report)")
			return
		}
	}

	rep := &Report{
		Channel: channel, Tool: in.fields["tool"], Note: in.fields["note"],
		NotePublic: Redact(in.fields["note"], facts, key),
		YAML:       doc, YAMLPublic: Redact(doc, facts, key), Facts: facts,
		IDHashes: facts.IDHashes(key), Consent: consent, ClientHash: client,
		Member: member, Model: model, Proposal: prop, Code: code, Answers: answers,
	}
	sum := sha256.Sum256([]byte(doc))
	rep.YAMLSHA256 = hex.EncodeToString(sum[:])

	// Every file's name (its sha256) is known before anything is placed, so
	// the insert can lock them: the files go into the store inside the
	// transaction that names them, and a takedown removing the same bytes
	// waits for it (Store.Insert, Store.RemoveUnreferenced).
	var places []func() error
	// The XM device IDs the report's words carry, for Identify: read from
	// each text file as prepare redacts it, so no text is held twice.
	devices := boards.DeviceIDs(doc, in.fields["note"])
	prepare := func(p part) (File, error) { return a.prepare(p, consent, facts, key, &places, &devices) }
	all := in.parts
	if in.backup != nil {
		name := "backup.bin"
		if raw {
			name = RawDumpName
		}
		all = append([]part{{kind: "backup", name: name, mime: "application/octet-stream", in: in.backup}}, all...)
	}
	for _, p := range all {
		f, err := prepare(p)
		if err != nil {
			a.fail(w, "a file", err)
			return
		}
		f.Own = f.Kind == "photo" && in.fields["own_photos"] == "yes"
		rep.Files = append(rep.Files, f)
	}
	err = st.Insert(ctx, rep, DailyPerClient, func() error {
		for _, place := range places {
			if err := place(); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, ErrOthersCode) {
		a.refuse(w, http.StatusBadRequest, code+": "+ErrOthersCode.Error()+"; send it signed out, from the camera, or take your own at "+clubURL(r))
		return
	}
	if errors.Is(err, ErrBadCode) {
		a.refuse(w, http.StatusBadRequest, code+": "+ErrBadCode.Error()+"; take a new one at "+clubURL(r)+" or send without it")
		return
	}
	if errors.Is(err, ErrQuota) {
		w.Header().Set("Retry-After", "3600")
		a.refuse(w, http.StatusTooManyRequests, fmt.Sprintf("%d reports a day from one address is the limit; send the rest tomorrow", DailyPerClient))
		return
	}
	if err != nil {
		a.fail(w, "the report", err)
		return
	}
	ident, err := IdentifyDevices(ctx, a.DB, facts, devices)
	if err != nil {
		a.Log.Warn("reports: identify failed", "report", rep.ID, "err", err)
	}
	a.Log.Info("reports: received", "report", rep.ID, "channel", channel, "chip", facts.ChipModel,
		"files", len(rep.Files), "consent", consent, "known", ident.Known, "member", rep.Member, "joins", rep.Joins)

	type receivedFile struct {
		Kind    string `json:"kind"`
		Name    string `json:"name"`
		Bytes   int64  `json:"bytes"`
		SHA256  string `json:"sha256"`
		Private bool   `json:"private,omitempty"`
	}
	files := []receivedFile{}
	for _, f := range rep.Files {
		files = append(files, receivedFile{f.Kind, f.Name, f.Bytes, f.SHA256, f.PublicSHA256 == ""})
	}
	out := map[string]any{
		"id": rep.ID, "status": "pending", "receipt_url": receiptURL(r, rep.ID),
		"received_at": rep.ReceivedAt, "backup_consent": consent,
		"facts": facts, "files": files, "identify": ident.Public(),
		"next": "OpenIPC's maintainers review each report before it is published. Nothing identifying the camera " +
			"(MAC, die ID, cloud ID) is ever shown; the receipt shows the report's state.",
	}
	photos := 0
	for _, f := range rep.Files {
		if f.Kind == "photo" {
			photos++
		}
	}
	if MarkingWanted(facts, rep.Model, rep.Proposal, rep.Joins+rep.Answers, photos) {
		// ipctool prints next; the site's forms read marking_wanted.
		out["marking_wanted"] = true
		out["next"] = out["next"].(string) + " ipctool found no board code, and the chip alone is shared by many boards: " +
			"a photo of the board's marking (the code printed on the PCB, or its sticker) is what lets a maintainer place it. " +
			"Send one from " + receiptURL(r, rep.ID) + ", which files it as this report's answer."
	}
	if raw {
		out["backup"] = map[string]any{"partitions": 0, "flash_bytes": in.backup.Bytes}
	} else if in.backup != nil {
		out["backup"] = map[string]any{"partitions": len(backup.Blocks), "flash_bytes": backup.Size()}
	}
	if rep.Member != "" {
		out["receipt_url"] = clubURL(r)
	}
	if rep.Claim != "" {
		// Shown once, to the sender: ipctool prints next, an agent hands
		// the code to the camera's owner.
		out["claim_code"] = rep.Claim
		out["next"] = out["next"].(string) + " To make this report yours in the OpenIPC Club -- listed with its state, " +
			"earning stars -- sign in at " + clubURL(r) + " and claim it with " + rep.Claim +
			". Keep the code to yourself: whoever has it can claim the report."
	}
	if rep.Joins != "" {
		out["joins"] = rep.Joins
	}
	if rep.Answers != "" {
		out["answers"] = rep.Answers
	}
	writeJSON(w, http.StatusCreated, out)
}

var formFields = map[string]bool{"consent": true, "channel": true, "tool": true, "note": true, "model": true,
	"maker": true, "board": true, "soc": true, "club": true, "answers": true, "own_photos": true}

// proposalOf is the camera a send proposes, nil when it proposes none: the
// send form's, for a board the catalogue does not have, with a photo of it.
func proposalOf(in *received, channel, model string) (*Proposal, error) {
	p := &Proposal{Maker: in.fields["maker"], Board: in.fields["board"], SoC: in.fields["soc"]}
	if p.Maker == "" && p.Board == "" && p.SoC == "" {
		return nil, nil
	}
	switch {
	case channel == "ipctool":
		return nil, errors.New("maker, board and soc are the send form's and an agent's fields: channel web or agent")
	case model != "":
		return nil, errors.New("a report names a catalogue board (model) or proposes a new one (maker, board), not both")
	case p.Maker == "" || p.Board == "":
		return nil, errors.New("a new camera needs its maker and its board's marking or model name")
	case utf8.RuneCountInString(p.Maker) > 80 || utf8.RuneCountInString(p.Board) > 80:
		return nil, errors.New("maker and board: at most 80 characters each")
	case utf8.RuneCountInString(p.SoC) > 40:
		return nil, errors.New("soc: at most 40 characters")
	}
	for _, pt := range in.parts {
		if pt.kind == "photo" {
			return p, nil
		}
	}
	return nil, errors.New("a new camera needs at least one photo of it")
}

// prepare makes a received file a report's, and adds to places what puts it
// in the store: the bytes, and for text a copy with the board's identifiers
// replaced. A backup is served only when its owner said public. devices,
// when not nil, gathers the XM device IDs the text files carry.
func (a *API) prepare(p part, consent string, facts Facts, key string, places *[]func() error, devices *[]string) (File, error) {
	f := File{Kind: p.kind, Name: p.name, Mime: p.mime, Bytes: p.in.Bytes, SHA256: p.in.Sum()}
	inc := p.in
	*places = append(*places, func() error { _, err := a.Files.Keep(inc); return err })
	switch {
	case p.kind == "backup" && consent != "public":
		// stored for the maintainers, never served
	case p.kind == "firmware":
		// The vendor's firmware as it is distributed, for the maintainers
		// (coupler's images are made from it): never served, whatever the
		// consent. What the sender packed into it -- partitions read from
		// their own camera, its configuration with them -- nothing reads.
	case textKinds[p.kind]:
		rd, err := p.in.Open()
		if err != nil {
			return f, err
		}
		text, err := io.ReadAll(rd)
		if err != nil {
			return f, err
		}
		if devices != nil {
			for _, d := range boards.DeviceIDs(string(text)) {
				if !slices.Contains(*devices, d) {
					*devices = append(*devices, d)
				}
			}
		}
		pub := []byte(Redact(string(text), facts, key))
		ps := sha256.Sum256(pub)
		f.PublicSHA256, f.PublicBytes = hex.EncodeToString(ps[:]), int64(len(pub))
		*places = append(*places, func() error { _, err := a.Files.Put(pub); return err })
	case p.kind == "photo":
		// Made twice, here for its sum and when it is placed, so that a
		// report of many photos does not hold every copy in memory.
		pub, err := strippedOf(p.in)
		if err != nil {
			return f, err
		}
		ps := sha256.Sum256(pub)
		f.PublicSHA256, f.PublicBytes = hex.EncodeToString(ps[:]), int64(len(pub))
		if f.PublicSHA256 != f.SHA256 {
			orig, want := f.SHA256, f.PublicSHA256
			*places = append(*places, func() error {
				// The original is in the store by now: the place before
				// this one kept it.
				src, err := a.Files.Read(orig)
				if err != nil {
					return err
				}
				pub, err := StripPhoto(src)
				if err != nil {
					return err
				}
				sum, err := a.Files.Put(pub)
				if err == nil && sum != want {
					err = fmt.Errorf("reports: a photo's stripped copy came out %s, not %s", sum, want)
				}
				return err
			})
		}
	default:
		f.PublicSHA256, f.PublicBytes = f.SHA256, f.Bytes
	}
	return f, nil
}

// flashImage: the size of a whole NOR or NAND chip as a programmer reads it,
// 1 to 256 MB. That is a power of two, or a SPI NAND read with its spare
// area, which programmers save by default and which holds what an exact copy
// needs: the bad-block markers, and the SoC flash controller's ECC when the
// driver turned the chip's own off. The spare area adds 1/32 of the data (64
// bytes per 2 KB page, 128 per 4 KB: a W25N01GV is 138,412,032 bytes,
// OpenIPC/firmware#3005) or 1/16 (128 bytes per 2 KB page: GD5F1GM7).
func flashImage(n int64) bool {
	if n < 1<<20 || n > MaxBackup {
		return false
	}
	for _, k := range []int64{32, 16} {
		if n%(k+1) == 0 {
			if p := n / (k + 1) * k; p >= 1<<20 && p&(p-1) == 0 {
				return true
			}
		}
	}
	return n&(n-1) == 0
}

// archiveDump: whether the received part starts like a compressed archive or
// a plain tar, as a camera's flash dump is kept when it was read partition by
// partition -- an eMMC camera's, which ipctool's backup cannot take
// (src/backup.c reads MTD) -- or as a maker's firmware archive ships. Such a
// file is neither ipctool's backup format nor a whole chip; the sender is
// told where it goes rather than how the parse failed.
func archiveDump(in *Incoming) bool {
	rd, err := in.Open()
	if err != nil {
		return false
	}
	head := make([]byte, 262)
	n, _ := io.ReadFull(rd, head)
	return archiveBytes(head[:n])
}

func archiveBytes(b []byte) bool {
	switch {
	case len(b) >= 2 && b[0] == 0x1f && b[1] == 0x8b: // gzip
		return true
	case len(b) >= 4 && b[0] == 0x28 && b[1] == 0xb5 && b[2] == 0x2f && b[3] == 0xfd: // zstd
		return true
	case len(b) >= 6 && bytes.Equal(b[:6], []byte{0xfd, '7', 'z', 'X', 'Z', 0x00}): // xz
		return true
	case len(b) >= 4 && b[0] == 'P' && b[1] == 'K': // zip
		return true
	case len(b) >= 262 && bytes.Equal(b[257:262], []byte("ustar")): // tar
		return true
	}
	return false
}

func clubURL(r *http.Request) string {
	host := r.Host
	if host == "" {
		host = "openipc.org"
	}
	return "https://" + host + "/club/"
}

func receiptURL(r *http.Request, id string) string {
	host := r.Host
	if host == "" {
		host = "openipc.org"
	}
	return "https://" + host + "/cameras/report/?id=" + id
}

var safeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// reportID is a report's id as NewID makes it.
var reportID = regexp.MustCompile(`^r-[a-z0-9]{8}$`)

func fileName(given, kind string, i int) string {
	n := safeName.ReplaceAllString(path.Base(strings.ReplaceAll(given, `\`, "/")), "_")
	n = strings.Trim(n, "._-")
	// Both ends of a long name: its start says what it is (a pinout is
	// one by its name, boards.ReportPhotoKind), its end what it holds.
	if len(n) > 120 {
		n = n[:60] + n[len(n)-60:]
	}
	if n == "" || n == "." {
		n = kind + "-" + strconv.Itoa(i)
	}
	return n
}

// read takes the body apart, streaming every file to .incoming/ as it
// arrives, so a 128 MB backup never sits in memory. An edit's body (Edit)
// is the same parts but for a report that already has its YAML and backup:
// note, maker, board and soc, files to add, and `remove` positions.
func (a *API) read(r *http.Request, edit bool) (*received, int, error) {
	in := &received{fields: map[string]string{}}
	in.discard = func() {
		in.backup.Discard()
		for _, p := range in.parts {
			p.in.Discard()
		}
	}
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct != "multipart/form-data" {
		body, err := io.ReadAll(io.LimitReader(r.Body, MaxYAML+1))
		if err != nil {
			return in, http.StatusBadRequest, errors.New("the body could not be read")
		}
		if len(body) > MaxYAML {
			return in, http.StatusRequestEntityTooLarge, fmt.Errorf("ipctool's output is larger than %d KB", MaxYAML>>10)
		}
		in.yaml = string(body)
		for _, k := range []string{"channel", "tool", "note", "club"} {
			in.fields[k] = r.URL.Query().Get(k)
		}
		return in, 0, nil
	}
	mr, err := r.MultipartReader()
	if err != nil {
		return in, http.StatusBadRequest, errors.New("the multipart body could not be read")
	}
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return in, http.StatusBadRequest, errors.New("the multipart body is cut short")
		}
		name := p.FormName()
		if edit {
			switch {
			case p.FileName() == "" && name == "remove":
				b, _ := io.ReadAll(io.LimitReader(p, 12))
				pos, err := strconv.Atoi(strings.TrimSpace(string(b)))
				if err != nil || pos < 1 {
					return in, http.StatusBadRequest, errors.New("remove: a file's position")
				}
				in.removes = append(in.removes, pos)
				continue
			case p.FileName() == "" && name != "note" && name != "maker" && name != "board" && name != "soc" && name != "consent" && name != "own_photos",
				name == "yaml":
				return in, http.StatusBadRequest, fmt.Errorf("%q cannot be edited: an edit changes the note, the camera proposed, adds or removes photos and text files, and adds a flash dump to a report without one", name)
			}
		}
		// "note" is both a field (a line of text) and a file kind (a note
		// file): a part with a filename is a file, one without is a field.
		isField := p.FileName() == "" && formFields[name]
		switch {
		case isField:
			b, err := io.ReadAll(io.LimitReader(p, maxField+1))
			if err != nil || len(b) > maxField || !utf8.Valid(b) {
				return in, http.StatusBadRequest, fmt.Errorf("%s: at most %d characters of text", name, maxField)
			}
			in.fields[name] = strings.TrimSpace(string(b))
		case name == "yaml":
			b, err := io.ReadAll(io.LimitReader(p, MaxYAML+1))
			if err != nil || len(b) > MaxYAML {
				return in, http.StatusRequestEntityTooLarge, fmt.Errorf("yaml: larger than %d KB", MaxYAML>>10)
			}
			in.yaml = string(b)
		case name == "backup":
			if in.backup != nil {
				return in, http.StatusBadRequest, errors.New("one backup per report")
			}
			inc, err := a.Files.Receive(p, MaxBackup)
			if err != nil {
				return in, sizeStatus(err), fmt.Errorf("backup: %v", err)
			}
			in.backup = inc
		case fileKinds[name] > 0:
			if len(in.parts) == maxFiles {
				return in, http.StatusBadRequest, fmt.Errorf("at most %d files per report", maxFiles)
			}
			inc, err := a.Files.Receive(p, fileKinds[name])
			if err != nil {
				return in, sizeStatus(err), fmt.Errorf("%s: %v", name, err)
			}
			pt := part{kind: name, name: fileName(p.FileName(), name, len(in.parts)+1), in: inc}
			in.parts = append(in.parts, pt)
			mt, err := sniff(inc, name)
			if err == nil && name == "photo" {
				err = strippable(inc)
			}
			if err != nil {
				return in, http.StatusUnsupportedMediaType, fmt.Errorf("%s %s: %v", name, pt.name, err)
			}
			in.parts[len(in.parts)-1].mime = mt
		default:
			return in, http.StatusBadRequest, fmt.Errorf("%q is not a part a report has: yaml, backup, photo, boot_log, uboot_env, note, document, firmware, consent, channel, tool, model, maker, board, soc, club, answers", name)
		}
	}
	if !edit && in.yaml == "" && in.backup == nil && in.fields["model"] == "" && in.fields["maker"] == "" && in.fields["board"] == "" &&
		in.fields["answers"] == "" {
		return in, http.StatusBadRequest, errors.New("a report needs ipctool's output: a yaml part, or a backup")
	}
	return in, 0, nil
}

func sizeStatus(err error) int {
	var big ErrTooLarge
	if errors.As(err, &big) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

// sniff decides a file's type from its bytes, never from what the client
// declared: photos are JPEG, PNG or WebP; text is text; a document is a PDF;
// firmware is anything but a picture or a PDF -- a vendor's archive or
// image in whatever format the vendor chose.
func sniff(in *Incoming, kind string) (string, error) {
	rd, err := in.Open()
	if err != nil {
		return "", err
	}
	head := make([]byte, 512)
	n, _ := io.ReadFull(rd, head)
	head = head[:n]
	got := http.DetectContentType(head)
	switch kind {
	case "photo":
		switch got {
		case "image/jpeg", "image/png", "image/webp":
			return got, nil
		}
		return "", errors.New("a photo is JPEG, PNG or WebP")
	case "document":
		if got == "application/pdf" {
			return got, nil
		}
		return "", errors.New("a document is a PDF")
	case "firmware":
		switch {
		case got == "application/zip", got == "application/x-gzip", got == "application/x-rar-compressed":
			return got, nil
		case strings.HasPrefix(got, "image/"), got == "application/pdf":
			// a photo or a manual picked in the wrong place; a script is
			// not refused: some vendors ship a self-extracting one
			return "", errors.New("firmware is the vendor's file as downloaded, an archive or an image, not a picture or a PDF")
		}
		return "application/octet-stream", nil
	default:
		if strings.HasPrefix(got, "text/plain") || got == "application/octet-stream" && printable(head) {
			return "text/plain; charset=utf-8", nil
		}
		return "", errors.New("a console capture is text")
	}
}

// strippable refuses a photo whose structure StripPhoto cannot walk: what
// it carries cannot be told, so it could not be published.
func strippable(in *Incoming) error {
	_, err := strippedOf(in)
	return err
}

// strippedOf is a received photo's public copy (StripPhoto).
func strippedOf(in *Incoming) ([]byte, error) {
	rd, err := in.Open()
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(rd)
	if err != nil {
		return nil, err
	}
	return StripPhoto(b)
}

// printable: a console capture with a stray control byte is still text.
func printable(b []byte) bool {
	bad := 0
	for _, c := range b {
		if c < 0x09 || (c > 0x0d && c < 0x20 && c != 0x1b) {
			bad++
		}
	}
	return bad*20 < len(b)+1
}

// view is GET /api/v1/reports/{id}: the receipt, and once published the
// report.
func (a *API) view(w http.ResponseWriter, r *http.Request) {
	v, err := a.store().Public(r.Context(), r.PathValue("id"))
	if errors.Is(err, ErrNotFound) {
		a.refuse(w, http.StatusNotFound, "no report has this id")
		return
	}
	if err != nil {
		a.fail(w, "the report", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// forModel is GET /api/v1/reports?model=<board model id>: the board's
// published reports, for its panel.
func (a *API) forModel(w http.ResponseWriter, r *http.Request) {
	model := r.URL.Query().Get("model")
	if model == "" || len(model) > 200 {
		a.refuse(w, http.StatusBadRequest, "?model= names a board of the catalogue")
		return
	}
	vs, err := a.store().ForModel(r.Context(), model)
	if err != nil {
		a.fail(w, "the board's reports", err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=60")
	_ = json.NewEncoder(w).Encode(map[string]any{"schema": 1, "model": model, "reports": vs})
}

// file is GET /api/v1/reports/{id}/files/{position}: a published report's
// file, handed to nginx to send. A private backup, or any file of an
// unpublished report, is a 404 -- the same as one that does not exist.
//
// The view links each file with ?v= and the start of its public copy's
// sha256 (VersionOf), so the address changes with the copy: a photo a
// reviewer blurs or hides after publishing is never answered from a cache
// holding the original. Such an address is the bytes it names for good and
// is cached for a year; one whose copy has since changed is a 404, and one
// without ?v= is cached for minutes.
func (a *API) file(w http.ResponseWriter, r *http.Request) {
	pos, err := strconv.Atoi(r.PathValue("position"))
	if err != nil || pos < 1 {
		http.NotFound(w, r)
		return
	}
	sum, name, mt, kind, err := a.store().Served(r.Context(), r.PathValue("id"), pos)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		a.fail(w, "the file", err)
		return
	}
	cache := "public, max-age=300"
	if v := r.URL.Query().Get("v"); v != "" {
		if v != VersionOf(sum) {
			w.Header().Set("Cache-Control", "no-store")
			http.NotFound(w, r)
			return
		}
		cache = "public, max-age=31536000, immutable"
	}
	if kind == "backup" {
		// A flash dump is fetched once, not shown on every board page, and
		// a reviewer can still make one private when it identifies the
		// camera: nothing keeps a copy, so after that every request asks,
		// and is answered 404.
		cache = "no-store"
	}
	a.send(w, r.PathValue("id"), sum, name, mt, kind, cache)
}

// VersionOf is the part of a public copy's sha256 its address carries.
func VersionOf(sum string) string {
	if len(sum) < 12 {
		return sum
	}
	return sum[:12]
}

// ServeStored is any file of a report -- a private backup too, as it was
// sent -- for its sender or a maintainer (internal/club decides who). The
// caller has checked; this only hands the file to nginx.
func (a *API) ServeStored(w http.ResponseWriter, r *http.Request, id string, position int) {
	sum, name, mt, kind, err := a.store().StoredFile(r.Context(), id, position)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		a.fail(w, "the file", err)
		return
	}
	a.send(w, id, sum, name, mt, kind, "private, no-store")
}

func (a *API) send(w http.ResponseWriter, id, sum, name, mt, kind, cache string) {
	disposition := "inline"
	if kind == "backup" || kind == "document" || kind == "firmware" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Type", mt)
	w.Header().Set("Content-Disposition", disposition+`; filename="`+id+"-"+name+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", cache)
	w.Header().Set("X-Accel-Redirect", strings.TrimSuffix(a.AccelPrefix, "/")+"/"+Rel(sum))
	w.WriteHeader(http.StatusOK)
}

// identify is POST /api/v1/boards/identify: which catalogue boards
// ipctool's output may be from, before anything is uploaded. Nothing is
// stored.
func (a *API) identify(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxYAML+1))
	if err != nil || len(body) > MaxYAML {
		a.refuse(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("send ipctool's output, at most %d KB", MaxYAML>>10))
		return
	}
	_, facts, err := Parse(string(body))
	if err != nil {
		a.refuse(w, http.StatusBadRequest, err.Error())
		return
	}
	id, err := Identify(r.Context(), a.DB, facts)
	if err != nil {
		a.fail(w, "identify", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"facts": facts, "identify": id})
}

func (a *API) refuse(w http.ResponseWriter, status int, reason string) {
	a.Log.Info("reports: refused", "status", status, "reason", reason)
	writeJSON(w, status, map[string]string{"error": reason})
}

func (a *API) fail(w http.ResponseWriter, what string, err error) {
	a.Log.Error("reports: "+what+" failed", "err", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "the report could not be stored; retry"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}
