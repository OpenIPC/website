/**
 * The codes Hikvision prints on other makers' chips, for /cameras/hikvision-chips.
 * What shows each is pages.hikvision_chips.ev_* in data/locales/boards.*.yml.
 *
 * confirmed: a boot log beside the code names this chip, or a maintainer knows it.
 * likely: the evidence fits this chip and no other the log could mean.
 * narrowed: the log names only the family these chips share.
 * listed: somebody's list says so, without evidence.
 */
export type CodeStatus = 'confirmed' | 'likely' | 'narrowed' | 'listed' | 'unknown';

export interface HikvisionChip {
  code: string;
  status: CodeStatus;
  /** Names as printed; one the catalogue has links to its page. */
  chips: string[];
}

export const HIKVISION_CHIPS: HikvisionChip[] = [
  { code: 'HK-2013-6', status: 'unknown', chips: [] },
  { code: 'HK-2013-7', status: 'narrowed', chips: ['Hi3516CV100', 'Hi3518CV100'] },
  { code: 'HK-2014-11', status: 'unknown', chips: [] },
  { code: 'HK-2015-1', status: 'narrowed', chips: ['Hi3516AV100', 'Hi3516DV100'] },
  { code: 'HK-2015-6', status: 'likely', chips: ['Hi3518EV200'] },
  { code: 'HK-2016-3', status: 'confirmed', chips: ['Hi3516CV300'] },
  { code: 'HK-2018-1', status: 'confirmed', chips: ['Hi3559AV100'] },
  { code: 'HK-2018-11', status: 'listed', chips: ['Fullhan'] },
  { code: 'HK-2018-12', status: 'listed', chips: ['Fullhan FH8852'] },
  { code: 'HK-2019-A16', status: 'unknown', chips: [] },
  { code: 'HK-2019-A17', status: 'unknown', chips: [] },
  { code: 'HK-2020-7', status: 'narrowed', chips: ['FH8852V200', 'FH8856V200'] },
  { code: 'HK-2020-8', status: 'unknown', chips: [] },
];

/** The ev_* key of a code: HK-2019-A16 -> 2019_a16. */
export const evidenceKey = (code: string) => code.slice(3).toLowerCase().replaceAll('-', '_');
