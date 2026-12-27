/**
 * What /low-latency says about receiving analog 5.8 GHz video with a Wi-Fi
 * adapter. Checked 2026-12-27 against the projects' own READMEs; they change
 * weekly, so recheck before editing.
 *
 * Adapters: snokvist/waybeam-sdr (README "What works", "Not supported"),
 * snokvist/fpvNOW (docs/install.md) and Auburn/fpvDROID (USB 2 is black and
 * white). The RTL8812AU and RTL8821AU have no logic-analyser block, which is
 * what the samples come from: OpenIPC/devourer docs/la-capture.md.
 *
 * Text is pages.low_latency.analog_adapter_<key>, analog_result_<key> and
 * analog_app_<key>.
 */
export interface AnalogAdapter {
  key: string;
  works: boolean;
}

export const ANALOG_ADAPTERS: AnalogAdapter[] = [
  { key: 'bu_usb3', works: true },
  { key: 'bu_usb2', works: true },
  { key: 'ce', works: true },
  { key: 'eu_cu', works: false },
  { key: 'au', works: false },
];

export interface AnalogApp {
  key: string;
  name: string;
  href: string;
}

export const ANALOG_APPS: AnalogApp[] = [
  { key: 'fpvdroid', name: 'fpvDROID', href: 'https://github.com/Auburn/fpvDROID' },
  { key: 'kepyur', name: 'Kepyur', href: 'https://github.com/gilankpam/kepyur' },
  { key: 'fpvnow', name: 'fpvNOW', href: 'https://github.com/snokvist/fpvNOW' },
  { key: 'playrx', name: 'Play RX', href: 'https://github.com/scerstt/PlayRX' },
];
