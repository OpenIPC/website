# sample-mirror

Keeps the training samples cameras sent to openipc.org on a training machine,
as the site has them: each sync fetches what is new and deletes what an owner
deleted. The privacy page promises that a deletion reaches the training
machines **within a day**; this tool is how.

1. In `/club`, as a maintainer, open **Tokens for your tools** and make one
   with **Reads the training samples** ticked. It reads no flash dumps. Pin it
   to the machine's address if that is fixed.
2. Put it in `~/.config/openipc/samples-token`, mode 0600.
3. `tools/sample-mirror/sample-mirror sync --dest DIR [--also HOST:DIR]`

`--also` keeps a copy on another machine over ssh: `raw/` as it is here, and
the same purge there. `status` exits 1 when a copy has not been up to date for
24 hours.

## Where to keep it

On a filesystem of its own that nothing snapshots or backs up: a deleted
sample would live on in either. On ZFS:

    sudo zfs create -o com.sun:auto-snapshot=false bigdata/openipc-field

Pictures show other people's plates and faces. The directory is 0700. Never
put it, or anything from it, in a git checkout, a cloud service or a bug report.

## What is in it

    raw/<sample>/       sample.json, frame.jpg, regions/<n>.jpg, as the site sent them
    index.jsonl         a line a sample: camera, time, light, trigger, models
    derived/            what you make of samples: crops, labels
    manifests/          lists of samples to train or test on

A deletion reaches `derived/` and `manifests/` only if a file there says whose
it is, in one of two ways:

- its name, or its directory's, begins with the sample's id: `s-0a1b2c3d4e-1.jpg`;
- it is a `.jsonl`, and every row has `"sample": "s-0a1b2c3d4e"`.

Anything else is reported on every sync, which then exits 1. Keep nothing made
of samples outside this directory, except trained weights and scores.

## Hourly

    cp tools/sample-mirror/sample-mirror ~/.local/bin/
    cp tools/sample-mirror/sample-mirror.{service,timer} ~/.config/systemd/user/
    systemctl --user edit sample-mirror.service    # --dest, --also
    systemctl --user enable --now sample-mirror.timer

Tests: `python3 tools/sample-mirror/test_sample_mirror.py`.
