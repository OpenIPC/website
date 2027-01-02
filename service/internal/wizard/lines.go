package wizard

import (
	"fmt"
	"strconv"
	"strings"
)

// doNotPaste stands for the helper's `do_not_copy_paste` span: a line that
// starts with markup, so it never reaches the exported lines and only sets a
// block's no_paste flag. Its text is irrelevant to the export; what matters is
// that it contains none of the caveat triggers below, which the English one
// ("# Enter commands line by line! ...") does not.
const doNotPaste = `<span class="text-danger"># Enter commands line by line! Do not copy and paste multiple lines at once!</span>`

// caveats is InstallationHelper::CAVEATS: trigger, then the note it earns,
// in the order the notes come out.
var caveats = [][2]string{
	{"printenv ethaddr", "mac_record_caveat_html"},
	{"sf lock", "lock_caveat_html"},
	// What the lock note says for a bootloader whose sf has no lock (the
	// MStar SDK's, mstarSDK): its driver unlocks only the chips it knows.
	{stagedErase, "stock_protect_caveat_html"},
	{"&&", "compound_caveat_html"},
}

// defibAgents are the chips defib's flash agent runs on, so the ones it can
// unlock a protected NOR chip on: the keys of `_CHIP_TO_AGENT` in defib's
// src/defib/agent/client.py. Elsewhere lock_caveat_html's way out through
// defib does not exist (#537), and the note names the programmer alone. A
// catalogue row for one variant of a chip (HI3516CV610-20S) is that chip.
var defibAgents = map[string]bool{
	"hi3516ev300": true, "hi3516ev200": true, "gk7205v200": true, "gk7205v300": true,
	"gk7202v300": true, "gk7605v100": true, "hi3516cv300": true, "hi3516cv500": true,
	"hi3516av300": true, "hi3516dv300": true, "hi3519v101": true, "hi3516av200": true,
	"hi3516cv610": true, "hi3516cv608": true, "hi3518ev200": true, "hi3520dv200": true,
	"hi3536dv100": true, "gk7205v500": true, "gk7205v510": true, "gk7205v530": true,
}

func (c *camera) defibAgent() bool {
	chip, _, _ := strings.Cut(c.soc.ModelDowncase(), "-")
	return defibAgents[chip]
}

func (c *camera) caveatsFor(lines []string) []string {
	notes := []string{}
	for _, cv := range caveats {
		for _, l := range lines {
			if strings.Contains(l, cv[0]) {
				note := cv[1]
				if note == "lock_caveat_html" && !c.defibAgent() {
					note = "lock_caveat_programmer_html"
				}
				notes = append(notes, note)
				break
			}
		}
	}
	return notes
}

// blocks is WizardExport::BLOCKS, in order.
var blocks = []string{
	"firmware_backup", "flashing_everything", "flashing_uboot", "flashing_linux",
	"preparing_environment", "post_flash_environment", "restore_from_backup",
}

func (c *camera) lines(block string) []string {
	switch block {
	case "firmware_backup":
		return c.firmwareBackup()
	case "flashing_everything":
		return c.flashingEverything()
	case "flashing_uboot":
		return c.flashingUboot()
	case "flashing_linux":
		return c.flashingLinux()
	case "preparing_environment":
		return append([]string{doNotPaste}, c.layoutCommands()...)
	case "post_flash_environment":
		return append([]string{doNotPaste}, c.postFlashCommands()...)
	case "restore_from_backup":
		return c.restoreFromBackup()
	}
	panic("unknown block " + block)
}

// fromSD is a camera whose files come off an SD card rather than TFTP: the
// form's one "load files from" menu (#660), whatever network the camera has.
// It used to need Wi-Fi as well, and both menus were hidden, so no reader
// could reach these steps.
func (c *camera) fromSD() bool { return c.sd == "sd" }

// tftp is a camera that fetches the files from the TFTP server, so its
// steps begin by giving it an address and the server's. Off a card neither
// is needed (#664).
func (c *camera) tftp() bool { return c.iface != "wifi" && !c.fromSD() }

func (c *camera) env() string {
	return "setenv ipaddr " + c.ip + "; setenv serverip " + c.server
}

func (c *camera) unlock(text []string) []string {
	if c.mstarSDK() {
		return append(text, "sf probe 0")
	}
	if c.flashType != "nand" {
		text = append(text, "sf probe 0; sf lock 0;")
	}
	return text
}

// guardedFlash is the one line that erases only after the transfer worked.
func (c *camera) guardedFlash(transfer, offset, eraseSize, writeSize string) string {
	return c.guardedWrite(transfer, offset, eraseSize, "write", writeSize)
}

// guardedWrite is guardedFlash with the write command named: `write.trimffs`
// for anything carrying a UBI image (see writeCmd).
func (c *camera) guardedWrite(transfer, offset, eraseSize, write, writeSize string) string {
	cmd := "sf"
	if c.flashType == "nand" {
		cmd = "nand"
	}
	return transfer + " && " + cmd + " erase " + offset + " " + eraseSize + " && " + cmd +
		" " + write + " " + c.soc.LoadAddress + " " + offset + " " + writeSize
}

// ubiFlash is guardedWrite for the UBI-only layout, where nothing on the
// flash has a size the wizard can know: the chip may be 128 MiB or bigger.
// The UBI partition is erased by name (`nand erase.part ubi`, which the
// u-boot-xmedia NAND build carries and the U-Boot step installs first), so
// to the end of the chip whatever its size; blocks left with stale data past
// the image would be corrupted PEBs to UBI. A full image, written from
// whatever U-Boot the camera has, erases the whole chip instead.
func (c *camera) ubiFlash(transfer string, whole bool) string {
	// The partition by name for the write too, so it lands where the erase
	// was: both resolve from the bootloader's mtdparts.
	erase, offset := "nand erase.part ubi", "ubi"
	if whole {
		erase, offset = "nand erase.chip", "0x0"
	}
	return transfer + " && " + erase + " && nand " + c.writeCmd() + " " + c.soc.LoadAddress + " " +
		offset + " ${filesize}"
}

func (c *camera) writeSizeFor(fixed string) string {
	if c.flashType == "nand" {
		return fixed
	}
	return "${filesize}"
}

func (c *camera) firmwareBackup() []string {
	if c.nand() {
		return c.nandBackup()
	}
	la := c.soc.LoadAddress
	text := []string{doNotPaste, "printenv ethaddr"}
	if c.tftp() {
		text = append(text, c.env())
	}
	if c.mstarSDK() && !c.fromSD() {
		// sfbin reads the chip itself; the read below is only for tftpput.
		return append(text,
			"sfbin "+la+" 0x0 "+c.backupFilename(),
			"# if there is no sfbin but tftpput then run these instead",
			"mw.b "+la+" 0xff "+c.flashSizeHex(),
			"sf probe 0; sf read "+la+" 0x0 "+c.flashSizeHex(),
			"tftpput "+la+" "+c.flashSizeHex()+" "+c.backupFilename())
	}
	text = append(text, "mw.b "+la+" 0xff "+c.flashSizeHex())
	text = append(text, "sf probe 0; sf read "+la+" 0x0 "+c.flashSizeHex())
	if c.fromSD() {
		text = append(text,
			"mmc dev 0; mmc erase 0x10 "+c.flashSizeBlocks()+"; mmc write "+la+" 0x10 "+c.flashSizeBlocks(),
			"",
			"# Use the following command to restore the backup to a file on a PC",
			"# (replace /dev/sdc with your SD card device):",
			"# sudo dd bs=512 skip=16 count="+c.flashSizeSectors()+" if=/dev/sdc of=./"+c.backupFilename())
	} else {
		text = append(text,
			"tftpput "+la+" "+c.flashSizeHex()+" "+c.backupFilename(),
			"# if there is no tftpput but tftp then run this instead",
			"# (the third argument is what makes tftp upload rather than download)",
			"tftp "+la+" "+c.backupFilename()+" "+c.flashSizeHex())
	}
	return text
}

// mstarSDK is a NOR camera whose stock U-Boot is the MStar SDK's, as
// SigmaStar's and MStar's are (#544). The steps that run on it are written
// for what it has:
//   - The backup is sfbin (CONFIG_MS_ISP_FLASH: sf probe, sf read from the
//     offset to the end of the chip, then a TFTP put). tftpput is compiled
//     out, and tftp is tftpboot, which takes no size (#627).
//   - Its sf has probe, read, write, erase and update, no lock: the driver
//     unlocks a chip it knows at init, and `sf lock 0` prints the usage.
//   - It is built without the hush parser, so a line joined with && prints
//     the usage; transfer, erase and write go on separate lines (stagedFlash).
//
// sfbin is in the SDK's NOR defconfig of every family these SoCs are
// (OpenIPC/u-boot-sigmastar: infinity2m, infinity3, infinity5, infinity6,
// infinity6b0, infinity6c, infinity6e, mercury6 all set CONFIG_MS_ISP_FLASH;
// only some spinand ones leave it out), and a vendor's infinity6c build
// (MC-J86, firmware#2758) lists it. tftpput stays as the fallback for a
// vendor that built without it.
func (c *camera) mstarSDK() bool {
	return !c.nand() && (c.soc.Vendor.Name == "SigmaStar" || c.soc.Vendor.Name == "MStar")
}

// stagedFlash is guardedFlash on separate lines, for a bootloader with no &&
// (mstarSDK): the erase is left to the reader once the transfer has worked.
// The guarded line follows for a camera already on OpenIPC's bootloader,
// which has &&, so a failed transfer there erases nothing.
func (c *camera) stagedFlash(transfer, offset, eraseSize, writeSize string) []string {
	return []string{
		transfer,
		stagedErase,
		"sf erase " + offset + " " + eraseSize,
		"sf write " + c.soc.LoadAddress + " " + offset + " " + writeSize,
		"# on OpenIPC's bootloader (it has &&) this one line does the same, erasing only after the transfer worked:",
		c.guardedFlash(transfer, offset, eraseSize, writeSize),
	}
}

// stagedErase is the line between a transfer and the erase stagedFlash
// leaves to the reader; it marks the steps that run on an MStar SDK stock
// U-Boot (see caveatsFor).
const stagedErase = "# only once that has loaded the whole file, erase and write:"

// load is the start of the line that brings a file into RAM at the load
// address: from the SD card, or over TFTP.
func (c *camera) load() string {
	if c.fromSD() {
		return "fatload mmc 0:1 " + c.soc.LoadAddress + " "
	}
	return "tftpboot " + c.soc.LoadAddress + " "
}

// ethaddrOnce is a camera on OpenIPC/u-boot's SigmaStar build (an mstarSDK
// SoC whose bootloader finds the layout). Its network driver sets a random
// ethaddr at boot (CONFIG_NET_RANDOM_ETHADDR), and without
// CONFIG_ENV_OVERWRITE ethaddr is write-once, so `setenv ethaddr` answers
// "Can't overwrite" and the address the reader typed is lost (#544). Linux's
// set_mac stores it instead: fw_setenv carries no such flag.
func (c *camera) ethaddrOnce() bool { return c.mstarSDK() && c.scansLayout() }

// setMAC is where ethaddrOnce sends the reader's address: Linux, after the
// first boot.
func (c *camera) setMAC() []string {
	return []string{
		"# This bootloader keeps the MAC address it made up on its first boot.",
		"# To give the camera yours, run this once it has booted into Linux:",
		"# set_mac " + c.mac,
	}
}

// A NAND chip is backed up in nandChunks pieces of nandChunkHex: 128 MiB is
// more than the RAM U-Boot has to hold it in. `nand read` and `nand write`
// skip bad blocks, so a piece holds the first good blocks from its offset
// and runs past its end by as many blocks as it skipped. The pieces are kept
// as separate files and go back piece by piece, at the same offsets, onto
// the chip they came from, which has the same bad blocks.
const (
	nandChunkHex    = "0x800000"
	nandChunkBlocks = 0x4000 // nandChunkHex in 512-byte SD card blocks
	nandChunkSize   = 0x800000
	nandChunks      = 16 // nandSizeHex / nandChunkHex
	nandBlockSize   = 0x20000
	// nandBootSize is what a restore writes plain at the start of the chip:
	// boot and env on the UBI-only layout, and the boot partition of the
	// stock layouts these SoCs ship with.
	nandBootSize = 0x100000
	nandBootHex  = "0x100000"
	// nandTailBadBlocks is how many bad blocks in the last piece the backup
	// gets round; each is one more branch on a line U-Boot reads into a
	// 1 KiB console buffer.
	nandTailBadBlocks = 4
)

// nandChunkSave sends piece i, size bytes long, to the TFTP server or the
// SD card.
func (c *camera) nandChunkSave(i, size int) string {
	la := c.soc.LoadAddress
	if c.fromSD() {
		return fmt.Sprintf("mmc write %s %s 0x%x", la, nandChunkBlock(i), size/512)
	}
	return fmt.Sprintf("tftpput %s 0x%x %s", la, size, c.nandChunkFilename(i))
}

// addHex adds n to the hex address a, as U-Boot reads it.
func addHex(a string, n int) string {
	v, err := strconv.ParseUint(strings.TrimPrefix(a, "0x"), 16, 64)
	if err != nil {
		panic("load address " + a + ": " + err.Error())
	}
	return fmt.Sprintf("0x%x", v+uint64(n))
}

func nandChunkOffset(i int) string { return fmt.Sprintf("0x%x", i*nandChunkSize) }

func nandChunkBlock(i int) string { return fmt.Sprintf("0x%x", 0x10+i*nandChunkBlocks) }

// nandChunkFilename is backupFilename with the piece number before ".bin".
func (c *camera) nandChunkFilename(i int) string {
	return strings.TrimSuffix(c.backupFilename(), ".bin") + fmt.Sprintf("-%02d.bin", i)
}

func (c *camera) nandBackup() []string {
	la := c.soc.LoadAddress
	text := []string{doNotPaste, "printenv ethaddr"}
	if c.tftp() {
		text = append(text, c.env())
	}
	text = append(text, "mw.b "+la+" 0xff "+nandChunkHex)
	if c.fromSD() {
		text = append(text, "mmc dev 0; mmc erase 0x10 "+c.flashSizeBlocks())
	}
	for i := 0; i < nandChunks-1; i++ {
		text = append(text, "nand read "+la+" "+nandChunkOffset(i)+" "+nandChunkHex+" && "+c.nandChunkSave(i, nandChunkSize))
	}
	// The last piece has no blocks after it to skip on to: with a bad block
	// in it, an 8 MiB read runs past the end of the chip and fails. Each
	// branch tries one block less, for up to nandTailBadBlocks of them.
	last := nandChunks - 1
	tail := ""
	for bad := 0; bad <= nandTailBadBlocks; bad++ {
		size := nandChunkSize - bad*nandBlockSize
		kw := "elif"
		if bad == 0 {
			kw = "if"
		}
		tail += fmt.Sprintf("%s nand read %s %s 0x%x; then %s; ", kw, la, nandChunkOffset(last), size, c.nandChunkSave(last, size))
	}
	text = append(text, tail+"fi")
	if c.fromSD() {
		text = append(text,
			"",
			"# Then copy the pieces to files on a PC. Run this there, without the leading #",
			"# (replace /dev/sdc with your SD card device):",
			fmt.Sprintf("# for i in $(seq 0 %d); do sudo dd bs=512 skip=$((16 + i * %d)) count=%d if=/dev/sdc of=./%s-$(printf %%02d $i).bin; done",
				nandChunks-1, nandChunkBlocks, nandChunkBlocks, strings.TrimSuffix(c.backupFilename(), ".bin")),
			"# The last piece comes off the card at 8 MiB even when it was read shorter;",
			"# the restore writes no more of it than fits before the end of the chip.")
	} else {
		text = append(text,
			"# if there is no tftpput but tftp then use it instead, with the file name",
			"# before the size (the third argument is what makes tftp upload):",
			"# nand read "+la+" 0x0 "+nandChunkHex+" && tftp "+la+" "+c.nandChunkFilename(0)+" "+nandChunkHex)
	}
	return text
}

func (c *camera) flashingEverything() []string {
	la := c.soc.LoadAddress
	fw := c.fullImageFilename()
	text := []string{doNotPaste}
	if !c.fromSD() {
		text = append(text, c.env())
	}
	text = append(text, "mw.b "+la+" 0xff "+c.stagingSizeHex())
	text = c.unlock(text)
	// The full image holds the UBI image, so on the UBI-only layout it goes
	// on with write.trimffs like rootfs.ubi does on its own.
	w := c.writeCmd()
	if c.ubi() {
		if c.fromSD() {
			text = append(text, c.ubiFlash("fatload mmc 0:1 "+la+" "+fw, true))
		} else {
			text = append(text,
				c.ubiFlash("tftpboot "+la+" "+fw, true),
				"# if there is no tftpboot but tftp then run this instead",
				c.ubiFlash("tftp "+la+" "+fw, true))
		}
		return append(text, "reset")
	}
	switch {
	case c.mstarSDK():
		text = append(text, c.stagedFlash(c.load()+fw, "0x0", c.flashSizeHex(), "${filesize}")...)
	case c.fromSD():
		text = append(text, c.guardedWrite("fatload mmc 0:1 "+la+" "+fw, "0x0", c.flashSizeHex(), w, "${filesize}"))
	default:
		text = append(text,
			c.guardedWrite("tftpboot "+la+" "+fw, "0x0", c.flashSizeHex(), w, "${filesize}"),
			"# if there is no tftpboot but tftp then run this instead",
			c.guardedWrite("tftp "+la+" "+fw, "0x0", c.flashSizeHex(), w, "${filesize}"))
	}
	return append(text, "reset")
}

func (c *camera) flashingUboot() []string {
	la := c.soc.LoadAddress
	ub := c.bootloader()
	size := c.bootSize()
	ws := c.writeSizeFor(size)
	text := []string{doNotPaste}
	if c.tftp() {
		text = append(text, c.env())
	}
	text = append(text, "mw.b "+la+" 0xff "+size)
	text = c.unlock(text)
	switch {
	case c.mstarSDK():
		text = append(text, c.stagedFlash(c.load()+ub, "0x0", size, ws)...)
	case c.fromSD():
		text = append(text, c.guardedFlash("fatload mmc 0:1 "+la+" "+ub, "0x0", size, ws))
	default:
		text = append(text,
			c.guardedFlash("tftpboot "+la+" "+ub, "0x0", size, ws),
			"# if there is no tftpboot but tftp then run this instead",
			c.guardedFlash("tftp "+la+" "+ub, "0x0", size, ws))
	}
	return append(text, "reset")
}

func (c *camera) flashingLinux() []string {
	text := c.writeFirmware()
	if c.macAddressCommand() && c.ethaddrOnce() {
		text = append(text, c.setMAC()...)
	}
	return text
}

// writeFirmware is flashingLinux's U-Boot part: the kernel and rootfs, or
// the one image that holds them, then reset.
func (c *camera) writeFirmware() []string {
	la := c.soc.LoadAddress
	s := c.bootloaderMacroSuffix()
	text := []string{doNotPaste}
	if c.iface != "wifi" {
		if c.tftp() {
			text = append(text, c.env())
		}
		if c.macAddressCommand() && !c.ethaddrOnce() {
			text = append(text, "setenv ethaddr "+c.mac)
		}
		text = append(text, "saveenv")
	}
	if c.ubi() {
		// The U-Boot step installed OpenIPC's NAND U-Boot, whose fwupd is
		// `run ur`: it fetches ${urfile} and writes it into the rootfs
		// volume, making the volumes on an empty UBI partition. urfile is
		// named for the board, whose build may not be the SoC's (GK7205V510
		// installs the GK7205V500 one).
		//
		// The erase first, on a line of its own: fwupd makes the volumes only
		// on an empty partition. Over what a vendor's firmware left there UBI
		// does not attach ("UBI init error 22") and nothing is written.
		text = append(text, "nand erase.part ubi")
		fw := "setenv urfile rootfs.ubifs." + c.board + "; run fwupd"
		if c.fromSD() {
			fw = "run srcmmc; " + fw
		}
		text = append(text, fw)
		return append(text, "reset")
	}
	if c.split {
		// One image, firmware.bin, where the environment ends (0x50000, or
		// the SoC's own), the rest of the chip erased in the same guarded
		// line: the kernel finds the uImage and the squashfs in it and makes
		// rootfs_data of what is left.
		fw := "firmware.bin." + c.board
		off, erase := hexUpper(c.splitOffset()), c.splitEraseSize()
		text = c.probe(text)
		if c.fromSD() {
			text = append(text, c.guardedFlash("fatload mmc 0:1 "+la+" "+fw, off, erase, "${filesize}"))
		} else {
			text = append(text,
				c.guardedFlash("tftpboot "+la+" "+fw, off, erase, "${filesize}"),
				"# if there is no tftpboot but tftp then run this instead",
				c.guardedFlash("tftp "+la+" "+fw, off, erase, "${filesize}"))
		}
		return append(text, "reset")
	}
	switch {
	case c.fromSD():
		text = c.writeLinux(text, "fatload mmc 0:1 "+la+" ")
	case c.scansLayout():
		text = c.writeLinux(text, "tftpboot "+la+" ")
	default:
		text = append(text, "run uk"+s+"; run ur"+s)
	}
	if c.flashType != "nand" && !c.scansLayout() {
		text = append(text, "sf erase "+c.overlayOffset()+" "+c.overlayMaxSize())
	}
	return append(text, "reset")
}

// probe readies the NOR for writing once the OpenIPC bootloader runs. The
// scansLayout ones have no `sf lock` (it prints the usage text); the older
// ones unlock with it.
func (c *camera) probe(text []string) []string {
	if c.scansLayout() {
		return append(text, "sf probe 0")
	}
	return c.unlock(text)
}

// writeLinux writes the kernel and the rootfs at the layout's offsets, each
// loaded by load followed by the file name.
func (c *camera) writeLinux(text []string, load string) []string {
	la := c.soc.LoadAddress
	text = append(text, "mw.b "+la+" 0xff 0x200000")
	text = c.probe(text)
	text = append(text, c.guardedFlash(load+"uImage."+c.board,
		c.kernelOffset(), c.kernelMaxSize(), "${filesize}"), "")
	text = append(text, "mw.b "+la+" 0xff 0x500000")
	text = c.probe(text)
	transfer := load + "rootfs.squashfs." + c.board
	if c.scansLayout() {
		// The bootloader sizes the rootfs partition from the image: 5 MiB,
		// or 10 MiB for one bigger than that on a chip over 8 MiB. So
		// rootfs_data starts at one of two places; the earlier one is
		// cleared to the end of the chip. In the rootfs line, after the
		// transfer worked, so a failed download leaves the old rootfs
		// whole; the rootfs erase that follows covers its own region again.
		transfer += " && sf erase " + c.scanOverlayOffset() + " " + c.scanOverlaySize()
	}
	return append(text, c.guardedFlash(transfer,
		c.rootfsOffset(), c.rootfsMaxSize(), "${filesize}"), "")
}

func (c *camera) restoreFromBackup() []string {
	if c.nand() {
		return c.nandRestore()
	}
	la := c.soc.LoadAddress
	ws := c.writeSizeFor(c.flashSizeHex())
	text := []string{doNotPaste}
	if c.tftp() {
		text = append(text, c.env())
	}
	text = append(text, "mw.b "+la+" 0xff "+c.stagingSizeHex())
	text = c.unlock(text)
	switch {
	case c.mstarSDK():
		text = append(text, c.stagedFlash(c.load()+c.backupFilename(), "0x0", c.flashSizeHex(), ws)...)
	case c.fromSD():
		text = append(text, c.guardedFlash("fatload mmc 0:1 "+la+" "+c.backupFilename(), "0x0", c.flashSizeHex(), ws))
	default:
		text = append(text, c.guardedFlash("tftpboot "+la+" "+c.backupFilename(), "0x0", c.flashSizeHex(), ws))
	}
	return text
}

// nandRestore writes the nandBackup pieces back in order. Each one erases
// its own range and the next piece's: a piece that skipped bad blocks on the
// way out runs into the next range on the way back, and that has to be
// erased before it is written. The next piece erases it again and writes the
// same data there, since its own read started at the same good blocks.
// Each writes ${filesize}, what was loaded, so a short file writes no RAM
// left over from the piece before.
func (c *camera) nandRestore() []string {
	la := c.soc.LoadAddress
	text := []string{doNotPaste}
	if c.tftp() {
		text = append(text, c.env())
	}
	text = append(text, "mw.b "+la+" 0xff "+nandChunkHex)
	load := func(i int) string {
		if c.fromSD() {
			return "fatload mmc 0:1 " + la + " " + c.nandChunkFilename(i)
		}
		return "tftpboot " + la + " " + c.nandChunkFilename(i)
	}
	// The first MiB of piece 0, the bootloader and its environment, goes on
	// with a plain write, as the install's U-Boot step does: the boot ROM
	// does not take a bootloader with unprogrammed pages in it, and one
	// written with write.trimffs never reaches U-Boot. Everything after it
	// is written as UBI is (see writeCmd). Piece 0 is always a full 8 MiB,
	// so the rest of it is a fixed size from a fixed address in the buffer.
	w := c.writeCmd()
	for i := 0; i < nandChunks-1; i++ {
		erase := fmt.Sprintf("0x%x", 2*nandChunkSize)
		if i == 0 && w != "write" {
			text = append(text, c.guardedWrite(load(i), "0x0", erase, "write", nandBootHex)+
				" && nand "+w+" "+addHex(la, nandBootSize)+" "+nandBootHex+fmt.Sprintf(" 0x%x", nandChunkSize-nandBootSize),
				// A bad block below the split makes the plain write run past
				// it, and U-Boot cannot work out where it stopped. Bad blocks
				// are rare there, and `nand bad` shows them.
				"# if `nand bad` lists a block below 0x100000, write piece 0 like this instead:",
				"# "+c.guardedWrite(load(i), "0x0", erase, "write", "${filesize}"))
			continue
		}
		text = append(text, c.guardedWrite(load(i), nandChunkOffset(i), erase, w, "${filesize}"))
	}
	// The last piece was read one block shorter for each bad block in it,
	// and a copy off the SD card is padded to 8 MiB again. Either way the
	// longest write that fits before the end of the chip is the piece: a
	// write that does not fit fails before it writes anything.
	last := nandChunks - 1
	off := nandChunkOffset(last)
	tail := "mw.b " + la + " 0xff " + nandChunkHex + "; if " + load(last) + " && nand erase " + off + " " + nandChunkHex + "; then "
	for bad := 0; bad <= nandTailBadBlocks; bad++ {
		kw := "elif"
		if bad == 0 {
			kw = "if"
		}
		tail += fmt.Sprintf("%s nand %s %s %s 0x%x; then echo restored; ", kw, w, la, off, nandChunkSize-bad*nandBlockSize)
	}
	return append(text, tail+"fi; fi")
}
