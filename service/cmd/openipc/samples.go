package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/OpenIPC/website/service/internal/config"
	"github.com/OpenIPC/website/service/internal/samples"
)

const samplesUsage = `usage: openipc samples
  list [--state s] [--model m] [--output o] [--why w] [--light l] [--logic name@rev] [--limit n]
                                       the newest samples a filter picks (JSON)
  stats [--days n]                     stages by model, logic revision, decision and light (JSON)
  takedown --member id | --camera k-... | --id s-... --note why
                                       delete samples, rows and pictures
  export --out dir [--model m] [--state accepted] [--since 2026-12-01]
                                       copy samples to dir: samples.jsonl (document, labels) and <id>/ (pictures)`

// samplesCommand is `openipc samples ...`, run in the web container; the
// review is on /club for maintainers.
func samplesCommand(ctx context.Context, cfg *config.Config, log *slog.Logger, args []string) error {
	if len(args) == 0 {
		return errors.New(samplesUsage)
	}
	pool, err := open(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	st := &samples.Store{DB: pool, Root: cfg.SamplesRoot}

	fs := flag.NewFlagSet("samples "+args[0], flag.ExitOnError)
	state := fs.String("state", "", "new, accepted or rejected")
	model := fs.String("model", "", "a model's name, or name@hash")
	output := fs.String("output", "", "boxes, quads, text, classes or mask")
	why := fs.String("why", "", "the trigger: uncertain, random, ...")
	light := fs.String("light", "", "day, night or unknown")
	logic := fs.String("logic", "", "name@rev of the logic after a stage")
	limit := fs.Int("limit", 50, "at most this many")
	days := fs.Int("days", 7, "the last this many days")
	member := fs.String("member", "", "a member's id")
	camera := fs.String("camera", "", "an enrolled camera, k-...")
	id := fs.String("id", "", "a sample, s-...")
	note := fs.String("note", "", "why, for the record")
	out := fs.String("out", "", "the directory to export into")
	since := fs.String("since", "", "the first day to export, YYYY-MM-DD")
	if _, err := parseInterleaved(fs, args[1:]); err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	switch args[0] {
	case "list":
		list, err := st.List(ctx, samples.Filter{State: *state, Model: *model, Output: *output, Why: *why,
			Light: *light, Logic: *logic, Limit: *limit})
		if err != nil {
			return err
		}
		return enc.Encode(list)
	case "stats":
		s, err := st.Stats(ctx, *days)
		if err != nil {
			return err
		}
		return enc.Encode(s)
	case "takedown":
		if *note == "" {
			return errors.New("takedown: --note says why, for the record")
		}
		n, err := st.Takedown(ctx, *member, *camera, *id)
		if err != nil {
			return err
		}
		log.Info("samples taken down", "member", *member, "camera", *camera, "id", *id, "count", n, "by", whoami(), "note", *note)
		fmt.Printf("%d sample(s) deleted\n", n)
		return nil
	case "export":
		if *out == "" {
			return errors.New("export: --out dir")
		}
		from := time.Time{}
		if *since != "" {
			if from, err = time.Parse("2006-01-02", *since); err != nil {
				return errors.New("export: --since YYYY-MM-DD")
			}
		}
		if err := os.MkdirAll(*out, 0o755); err != nil {
			return err
		}
		f, err := os.Create(filepath.Join(*out, "samples.jsonl"))
		if err != nil {
			return err
		}
		defer f.Close()
		w := json.NewEncoder(f)
		n := 0
		err = st.Export(ctx, *model, *state, from, func(e samples.Exported) error {
			if err := copyDir(filepath.Join(cfg.SamplesRoot, e.ID), filepath.Join(*out, e.ID)); err != nil {
				return err
			}
			n++
			return w.Encode(e)
		})
		if err != nil {
			return err
		}
		fmt.Printf("%d sample(s) exported to %s\n", n, *out)
		return f.Close()
	}
	return errors.New(samplesUsage)
}

// copyDir copies a sample's directory (sample.json, frame.jpg, regions/).
func copyDir(src, dst string) error {
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		o, err := os.Create(to)
		if err != nil {
			return err
		}
		if _, err := io.Copy(o, in); err != nil {
			o.Close()
			return err
		}
		return o.Close()
	})
}
