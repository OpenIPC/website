package firmware

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
)

// The UBI device of the UBI-only NAND layout, made from the release's
// rootfs.ubifs the way the firmware build made rootfs.ubi before its packages
// stopped carrying it: the board's ubinize-nand.cfg (rootfs, then an
// autoresize rootfs_data), the rootfs volume 4 MiB above its image
// (general/external.mk), on 128 KiB erase blocks of 2 KiB pages
// (BR2_TARGET_ROOTFS_UBI_PEBSIZE and _SUBSIZE).
var ubinizeBin = "ubinize"

// ubinize writes the UBI image of ubifs to out, killed when ctx (the build's
// deadline) ends. A variable, so the tests can stand in for the tool.
var ubinize = func(ctx context.Context, ubifs, out string) error {
	st, err := os.Stat(ubifs)
	if err != nil {
		return err
	}
	cfg := out + ".cfg"
	body := fmt.Sprintf(`[rootfs]
mode=ubi
vol_id=0
vol_type=dynamic
vol_name=rootfs
vol_alignment=1
image=%s
vol_size=%d

[rootfs_data]
mode=ubi
vol_id=1
vol_type=dynamic
vol_name=rootfs_data
vol_alignment=1
vol_size=2MiB
vol_flags=autoresize
`, ubifs, st.Size()+4<<20)
	if err := os.WriteFile(cfg, []byte(body), 0o644); err != nil {
		return err
	}
	defer os.Remove(cfg)
	if b, err := exec.CommandContext(ctx, ubinizeBin, "-o", out, "-p", "0x20000", "-m", "2048", "-s", "2048", cfg).CombinedOutput(); err != nil {
		return fmt.Errorf("ubinize: %w: %s", err, b)
	}
	return nil
}

// ubinizeMember spools the member to dir, makes its UBI image and copies that
// to the part's offset, refusing it when it overruns the part. The scratch
// files are .tmp- files, so what a killed build leaves Keep sweeps.
func ubinizeMember(ctx context.Context, src io.Reader, dir string, dst *os.File, p part, fits func(part, int64) error) (int64, error) {
	f, err := os.CreateTemp(dir, ".tmp-ubinize-*.ubifs")
	if err != nil {
		return 0, err
	}
	ubifs := f.Name()
	defer os.Remove(ubifs)
	if _, err := io.Copy(f, src); err != nil {
		f.Close()
		return 0, err
	}
	if err := f.Close(); err != nil {
		return 0, err
	}
	out := ubifs + ".ubi"
	defer os.Remove(out)
	if err := ubinize(ctx, ubifs, out); err != nil {
		return 0, err
	}
	u, err := os.Open(out)
	if err != nil {
		return 0, err
	}
	defer u.Close()
	st, err := u.Stat()
	if err != nil {
		return 0, err
	}
	if err := fits(p, st.Size()); err != nil {
		return 0, err
	}
	return io.Copy(io.NewOffsetWriter(dst, p.offset), u)
}
