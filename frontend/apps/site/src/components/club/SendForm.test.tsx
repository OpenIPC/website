// @vitest-environment jsdom
/**
 * The board panel's send form, rendered: what it posts is what the service
 * reads (service/internal/reports Submit) -- channel web, the board, the
 * pasted text as the kind chosen, and a dump private unless ticked.
 */
import { afterEach, describe, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, waitFor } from '@testing-library/preact';
import { useBoardsTranslations } from '../../lib/boards-i18n';
import { clock, secondsLeft } from '../../lib/club';
import SendForm from './SendForm.tsx';

const t = useBoardsTranslations('en');

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  localStorage.clear();
});

function capture() {
  const sent: FormData[] = [];
  vi.stubGlobal('fetch', vi.fn(async (_url: string, init?: RequestInit) => {
    sent.push(init?.body as FormData);
    return new Response(JSON.stringify({ id: 'r-abcd2345', receipt_url: '', files: [] }), { status: 201 });
  }));
  return sent;
}

describe('the send form', () => {
  test('posts the pasted console as uboot_env for the board, and shows the receipt', async () => {
    const sent = capture();
    const { container, getByText } = render(<SendForm model="anjoy-ms-j10" kind="uboot_env" locale="en" t={t} />);
    fireEvent.input(container.querySelector('textarea')!, { target: { value: 'bootcmd=sf probe 0\n' } });
    fireEvent.submit(container.querySelector('form')!);
    await waitFor(() => expect(getByText(/Received as r-abcd2345/)).toBeTruthy());
    const f = sent[0];
    expect(f.get('channel')).toBe('web');
    expect(f.get('model')).toBe('anjoy-ms-j10');
    expect(await (f.get('uboot_env') as File).text()).toBe('bootcmd=sf probe 0\n');
    expect(f.get('consent')).toBeNull();
    // A guest's receipt is the receipt page, not the club.
    expect(container.querySelector('a[href="/cameras/report?id=r-abcd2345"]')).not.toBeNull();
  });

  test('says what each text kind is: a console stopped at the prompt, or the whole boot', () => {
    const { getByRole, queryByText } = render(<SendForm model="anjoy-ms-j10" kind="uboot_env" locale="en" t={t} />);
    expect(queryByText(/run help, printenv and version/)).not.toBeNull();
    fireEvent.click(getByRole('button', { name: /Boot log/ }));
    expect(queryByText(/run help, printenv and version/)).toBeNull();
    expect(queryByText(/from power-on to the login prompt/)).not.toBeNull();
    fireEvent.click(getByRole('button', { name: /Photos/ }));
    expect(queryByText(/from power-on to the login prompt/)).toBeNull();
  });

  test('a dump is offered for 3 to 10 stars: a programmer read earns 3, ipctool 10', () => {
    const { getByRole } = render(<SendForm model="anjoy-ms-j10" kind="photo" locale="en" t={t} />);
    expect(getByRole('button', { name: /Full flash dump/ }).textContent).toContain('+3–10 ★');
    expect(getByRole('button', { name: /Photos/ }).textContent).toContain('+1 ★');
  });

  test('a dump is private unless its owner ticks the box', async () => {
    const sent = capture();
    const { container, getByText } = render(<SendForm model="anjoy-ms-j10" kind="backup" locale="en" t={t} />);
    const dump = new File([new Uint8Array(1 << 20)], 'flash.bin');
    fireEvent.change(container.querySelector('input[type=file]')!, { target: { files: [dump] } });
    fireEvent.submit(container.querySelector('form')!);
    await waitFor(() => expect(getByText(/Received/)).toBeTruthy());
    expect(sent[0].get('consent')).toBe('private');
    expect((sent[0].get('backup') as File).name).toBe('flash.bin');
  });

  test('stock firmware goes as the files of its archive, several at once, with no consent (#600)', async () => {
    const sent = capture();
    const { container, getByRole, getByText, queryByText } = render(<SendForm model="anjoy-ms-j10" kind="photo" locale="en" t={t} />);
    fireEvent.click(getByRole('button', { name: /Stock firmware/ }));
    expect(queryByText(/anyone can download it from the board's page/)).not.toBeNull();
    const input = container.querySelector('input[type=file]') as HTMLInputElement;
    expect(input.multiple).toBe(true);
    const files = [new File([new Uint8Array(64)], 'u-boot.bin'), new File([new Uint8Array(64)], 'program.bin')];
    fireEvent.change(input, { target: { files } });
    fireEvent.submit(container.querySelector('form')!);
    await waitFor(() => expect(getByText(/Received/)).toBeTruthy());
    expect(sent[0].getAll('firmware').map((f) => (f as File).name)).toEqual(['u-boot.bin', 'program.bin']);
    expect(sent[0].get('consent')).toBeNull();
  });

  test('text pasted for a log does not count once firmware is chosen instead', () => {
    const sent = capture();
    const { container, getByRole } = render(<SendForm model="anjoy-ms-j10" kind="boot_log" locale="en" t={t} />);
    fireEvent.input(container.querySelector('textarea')!, { target: { value: 'U-Boot 2016.11\n' } });
    fireEvent.click(getByRole('button', { name: /Stock firmware/ }));
    fireEvent.submit(container.querySelector('form')!);
    expect(getByRole('alert').textContent).toBe(t('club.send_empty'));
    expect(sent).toHaveLength(0);
  });

  test('more than one request carries is refused before it is sent', () => {
    const sent = capture();
    const { container, getByRole } = render(<SendForm model="anjoy-ms-j10" kind="firmware" locale="en" t={t} />);
    // Sized without the bytes: nothing this large is allocated.
    const big = (name: string) => Object.defineProperty(new File([], name), 'size', { value: 150 << 20 });
    fireEvent.change(container.querySelector('input[type=file]')!, { target: { files: [big('a.bin'), big('b.bin')] } });
    fireEvent.submit(container.querySelector('form')!);
    expect(getByRole('alert').textContent).toContain('at most 290 MB');
    expect(sent).toHaveLength(0);
  });

  test('refuses to send nothing, without a request', () => {
    const sent = capture();
    const { container, getByRole } = render(<SendForm model="anjoy-ms-j10" kind="boot_log" locale="en" t={t} />);
    fireEvent.submit(container.querySelector('form')!);
    expect(getByRole('alert').textContent).toBe(t('club.send_empty'));
    expect(sent).toHaveLength(0);
  });

  test('a visitor who never signed in is not asked who they are', () => {
    const f = capture();
    render(<SendForm model="anjoy-ms-j10" kind="boot_log" locale="en" t={t} />);
    expect(f).toHaveLength(0);
    expect(fetch).not.toHaveBeenCalled();
  });
});

describe('the Telegram countdown', () => {
  test('counts down to zero and prints minutes', () => {
    expect(secondsLeft('2026-10-02T10:10:00Z', Date.parse('2026-10-02T10:00:19Z'))).toBe(581);
    expect(secondsLeft('2026-10-02T10:00:00Z', Date.parse('2026-10-02T10:05:00Z'))).toBe(0);
    expect(clock(581)).toBe('9:41');
    expect(clock(5)).toBe('0:05');
  });
});

describe('a browser that signed in before', () => {
  test('says nothing about signing in until it knows, then names the member', async () => {
    localStorage.setItem('openipc.club', '1');
    let answer: (r: Response) => void = () => {};
    vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>((r) => { answer = r; })));
    const { queryByText, findByText } = render(<SendForm model="anjoy-ms-j10" kind="boot_log" locale="en" t={t} />);
    expect(queryByText(/without signing in/)).toBeNull();
    answer(new Response(JSON.stringify({ member: { id: 'm-1', name: 'Ivan', maintainer: false, quiet: false, identities: [], stars: 3, pending: 0 }, sign_in: {} })));
    expect(await findByText(/Signed in as Ivan/)).toBeTruthy();
  });
});

test('an answer with nothing but the note it opens with is not sent', () => {
  const fetch = vi.fn();
  vi.stubGlobal('fetch', fetch);
  const { container, getByRole, getByLabelText } = render(<SendForm answers="r-xg25iffz" kind="photo" locale="en" t={t} />);
  expect((getByLabelText(/Anything else/) as HTMLInputElement).value).toBe('About r-xg25iffz: ');
  fireEvent.submit(container.querySelector('form')!);
  expect(getByRole('alert').textContent).toBe('Add a file, a photo or some text first.');
  // Nor with the note cleared.
  fireEvent.input(getByLabelText(/Anything else/), { target: { value: '  ' } });
  fireEvent.submit(container.querySelector('form')!);
  expect(getByRole('alert').textContent).toBe('Add a file, a photo or some text first.');
  expect(fetch).not.toHaveBeenCalled();
});

test('choosing the kind already chosen keeps the file picked for it', async () => {
  const sent: FormData[] = [];
  vi.stubGlobal('fetch', vi.fn(async (_url: string, init?: RequestInit) => {
    sent.push(init?.body as FormData);
    return new Response(JSON.stringify({ id: 'r-ans23456', receipt_url: '', files: [], answers: 'r-xg25iffz' }), { status: 201 });
  }));
  const { container, getByText } = render(<SendForm answers="r-xg25iffz" kind="boot_log" locale="en" t={t} />);
  const input = () => container.querySelector('input[type="file"]') as HTMLInputElement;
  const picked = input();
  fireEvent.change(picked, { target: { files: [new File(['U-Boot 2014.04'], 'boot.txt', { type: 'text/plain' })] } });
  fireEvent.click(getByText('Boot log'));
  expect(input()).toBe(picked);
  fireEvent.submit(container.querySelector('form')!);
  await waitFor(() => expect(sent).toHaveLength(1));
  expect((sent[0].getAll('boot_log')[0] as File).name).toBe('boot.txt');
});

test('another kind starts with an empty file input', () => {
  const { container, getByText } = render(<SendForm answers="r-xg25iffz" kind="boot_log" locale="en" t={t} />);
  const picked = container.querySelector('input[type="file"]')!;
  fireEvent.change(picked, { target: { files: [new File(['x'], 'boot.txt', { type: 'text/plain' })] } });
  fireEvent.click(getByText('U-Boot console'));
  const now = container.querySelector('input[type="file"]') as HTMLInputElement;
  expect(now).not.toBe(picked);
  expect(now.files?.length ?? 0).toBe(0);
});
