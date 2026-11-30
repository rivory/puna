package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"text/tabwriter"

	"github.com/rivory/puna/catalog"
	"github.com/rivory/puna/fetch"
	"github.com/rivory/puna/hardware"
)

func gib(b int64) string { return fmt.Sprintf("%.1f GB", float64(b)/(1<<30)) }

func hardwareCmd(args []string) error {
	fs := flag.NewFlagSet("hardware", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	hw, err := hardware.Detect()
	if err != nil {
		return err
	}
	fmt.Printf("chip:       %s\ncores:      %d\nmemory:     %s (%s usable)\nbackend:    %s\nbandwidth:  ~%.0f GB/s (%s)\n",
		hw.Chip, hw.Cores, gib(int64(hw.RAMBytes)), gib(int64(hw.UsableBytes)), hw.Accelerator, hw.BandwidthGBs, hw.BandwidthSource)
	return nil
}

func modelsCmd(args []string) error {
	fs := flag.NewFlagSet("models", flag.ContinueOnError)
	tag := fs.String("tag", "", "only models with this tag (chat, coder, tiny, small, medium, large, server)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tSIZE\tLICENSE\tTAGS")
	for _, e := range catalog.Default().Entries {
		if *tag != "" && !e.HasTag(*tag) {
			continue
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", e.ID, e.Name, gib(e.SizeBytes), e.License, strings.Join(e.Tags, ","))
	}
	return tw.Flush()
}

func recommendCmd(args []string) error {
	fs := flag.NewFlagSet("recommend", flag.ContinueOnError)
	ctx := fs.Int("ctx", 0, "context size you plan to use (0 = 4096)")
	tag := fs.String("tag", "", "only models with this tag (for example coder)")
	commercial := fs.Bool("commercial", false, "only models whose license allows commercial use")
	minTPS := fs.Float64("min-tps", 0, "minimum estimated tokens/s (0 = 5)")
	all := fs.Bool("all", false, "also list models that are too big or too slow")
	if err := fs.Parse(args); err != nil {
		return err
	}
	hw, err := hardware.Detect()
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "%s\n\n", hw)
	recs := catalog.Default().Recommend(hw, catalog.Constraints{
		Context: *ctx, Tag: *tag, CommercialOnly: *commercial, MinTokensPerSec: *minTPS, IncludeUnsuitable: *all})
	if len(recs) == 0 {
		return errors.New("no model in the catalog fits this machine with these constraints (try -all, a smaller -ctx or a lower -min-tps)")
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tFIT\tMEMORY\t~TOK/S\tLICENSE\tNOTE")
	for _, r := range recs {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%.0f\t%s\t%s\n", r.Entry.ID, r.Fit, gib(r.NeedBytes), r.TokensPerS, r.Entry.License, r.Reason)
	}
	tw.Flush()
	fmt.Fprintln(os.Stderr, "\nspeeds are estimates from memory bandwidth (provisional); download with: puna pull ID")
	return nil
}

func pullCmd(args []string) error {
	fs := flag.NewFlagSet("pull", flag.ContinueOnError)
	dir := fs.String("dir", "", "directory to save into (default: the puna model cache)")
	token := fs.String("token", os.Getenv("HF_TOKEN"), "bearer token for gated models (default $HF_TOKEN)")
	url := fs.String("url", "", "download this URL instead of a catalog model (requires -file)")
	file := fs.String("file", "", "file name to save as (with -url)")
	sum := fs.String("sha256", "", "expected sha256 (with -url, recommended)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var o fetch.Options
	o.Token = *token
	var src, name string
	switch {
	case *url != "":
		if *file == "" {
			return errors.New("-url needs -file")
		}
		src, name, o.SHA256 = *url, *file, *sum
	case fs.NArg() == 1:
		e, ok := catalog.Default().Get(fs.Arg(0))
		if !ok {
			return fmt.Errorf("unknown model %q (see: puna models)", fs.Arg(0))
		}
		src, name, o.SHA256 = e.URL, e.File, e.SHA256
	default:
		return errors.New("usage: puna pull [flags] MODEL_ID   (or: puna pull -url URL -file NAME)")
	}
	d := *dir
	if d == "" {
		var err error
		if d, err = fetch.CacheDir(); err != nil {
			return err
		}
	}
	o.Progress = func(done, total int64) {
		if total > 0 {
			fmt.Fprintf(os.Stderr, "\r%s  %5.1f%%  %s / %s", name, 100*float64(done)/float64(total), gib(done), gib(total))
		} else {
			fmt.Fprintf(os.Stderr, "\r%s  %s", name, gib(done))
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	path, err := fetch.Download(ctx, src, d, name, o)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return errors.New("interrupted; run the same command again to resume")
		}
		return err
	}
	fmt.Println(path)
	return nil
}
