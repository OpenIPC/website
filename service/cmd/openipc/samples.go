package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"time"

	"github.com/OpenIPC/website/service/internal/config"
	"github.com/OpenIPC/website/service/internal/samples"
)

const samplesUsage = `usage: openipc samples
  export --out dir [--model m] [--since 2026-12-01]
                                       copy samples to dir for the training machines: samples.jsonl and <id>/ (pictures)
  takedown --member id | --camera k-... | --id s-... --note why
                                       delete samples, rows and pictures`

// samplesCommand is `openipc samples ...`, run in the web container: the
// export the training job takes, and a takedown.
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
	model := fs.String("model", "", "a model's name, or name@hash")
	member := fs.String("member", "", "a member's id")
	camera := fs.String("camera", "", "an enrolled camera, k-...")
	id := fs.String("id", "", "a sample, s-...")
	note := fs.String("note", "", "why, for the record")
	out := fs.String("out", "", "the directory to export into")
	since := fs.String("since", "", "the first day to export, YYYY-MM-DD")
	if _, err := parseInterleaved(fs, args[1:]); err != nil {
		return err
	}
	switch args[0] {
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
		n, err := st.ExportTo(ctx, *out, *model, from)
		if err != nil {
			return err
		}
		fmt.Printf("%d sample(s) exported to %s\n", n, *out)
		return nil
	}
	return errors.New(samplesUsage)
}
