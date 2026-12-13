/**
 * Which flash chips are installed from the camera's own bootloader (#662).
 *
 * NT98566's only OpenIPC bootloader is a NOR build. Its NOR install is
 * guided; NAND, whose package is published beside it, is the stock path the
 * whole page used to be -- the package, the backup and the restore -- and
 * never the full image, which would carry the NOR build.
 */
import { describe, expect, test } from 'vitest';
import { splitInstall, stockBootloaderFor, stockBundleText } from './wizard-result';

const guided = { bootloader_published: true, availability: 'wizard', load_address: '0x01000000' };

describe('stockBootloaderFor', () => {
  test('NAND on a NOR-only bootloader is the stock path, NOR stays guided', () => {
    const doc = { ...guided, nand_stock_only: true };
    expect(stockBootloaderFor(doc, 'nand')).toBe(true);
    expect(stockBootloaderFor(doc, 'nor8m')).toBe(false);
  });

  test('a SoC with a NAND bootloader of its own is guided on NAND', () => {
    expect(stockBootloaderFor(guided, 'nand')).toBe(false);
  });

  test('without a load address there is no stock page to give', () => {
    expect(stockBootloaderFor({ ...guided, load_address: '', nand_stock_only: true }, 'nand')).toBe(false);
  });

  test('a SoC with no OpenIPC bootloader is stock on every chip, as before', () => {
    const none = { bootloader_published: false, availability: 'firmware_only', load_address: '0xA1000000' };
    expect(stockBootloaderFor(none, 'nor8m')).toBe(true);
    expect(stockBootloaderFor(none, 'nand')).toBe(true);
  });
});

describe('stockBundleText', () => {
  const doc = { kernel_file: 'uImage.xm530', rootfs_file: 'rootfs.squashfs.xm530' };

  test('a split bundle names its one firmware.bin, over TFTP and on an SD card', () => {
    const split = { firmware_file: 'firmware.bin.xm530' };
    expect(stockBundleText(doc, split, false)).toEqual({
      bundle: 'stock_bundle_split_info_html', info: 'stock_split_info_html', title: 'stock_split_title',
      args: { firmware: 'firmware.bin.xm530' },
    });
    expect(stockBundleText(doc, split, true).bundle).toBe('stock_bundle_split_info_sd_html');
  });

  test('a plain bundle, or none, names the kernel and the root filesystem', () => {
    for (const bundle of [{}, undefined]) {
      expect(stockBundleText(doc, bundle, false)).toEqual({
        bundle: 'stock_bundle_info_html', info: 'stock_info_html', title: 'stock_title',
        args: { kernel: 'uImage.xm530', rootfs: 'rootfs.squashfs.xm530' },
      });
    }
    expect(stockBundleText(doc, {}, true).bundle).toBe('stock_bundle_info_sd_html');
  });
});

describe('splitInstall', () => {
  const bundle = (release: string, split: boolean) => ({
    flash_type: 'nor', release, url: '', filename: '', ...(split ? { firmware_file: 'firmware.bin.xm530' } : {}),
  });

  test('a NOR chip on an edition published split takes no layout', () => {
    const doc = { published: [bundle('lite', true), bundle('ultimate', false)] };
    for (const chip of ['nor8m', 'nor16m', 'nor32m']) expect(splitInstall(doc, chip, 'lite')).toBe(true);
    expect(splitInstall(doc, 'nor16m', 'ultimate')).toBe(false);
    expect(splitInstall(doc, 'nand', 'lite')).toBe(false);
  });

  test('before the split package is published the layouts are offered as before', () => {
    expect(splitInstall({ published: [bundle('lite', false)] }, 'nor16m', 'lite')).toBe(false);
  });
});
