/**
 * Which flash chips are installed from the camera's own bootloader (#662).
 *
 * NT98566's only OpenIPC bootloader is a NOR build. Its NOR install is
 * guided; NAND, whose package is published beside it, is the stock path the
 * whole page used to be -- the package, the backup and the restore -- and
 * never the full image, which would carry the NOR build.
 */
import { describe, expect, test } from 'vitest';
import { stockBootloaderFor } from './wizard-result';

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
