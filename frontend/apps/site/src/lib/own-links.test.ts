import { describe, expect, test } from 'vitest';
import { hasForeignLink, pieces } from './own-links';

// The same links as service/internal/wallstars/about_links_test.go.
describe('only the project\'s own links', () => {
  test.each([
    'https://openipc.org/cameras/boards/x?a=1#b', 'https://openipc.ru',
    'https://github.com/OpenIPC/firmware/issues/1', 'https://github.com/openipc', 'HTTPS://OPENIPC.ORG/',
  ])('%s is a link', (link) => {
    expect(hasForeignLink(`see (${link}).`)).toBe(false);
    expect(pieces(`see (${link}).`)).toEqual([{ text: 'see (' }, { text: link, href: new URL(link).href }, { text: ').' }]);
  });

  test.each([
    'http://openipc.org/', 'https://openipc.com/', 'https://openipc.org.evil.com/', 'https://evil.com/https://openipc.org/',
    'https://openipc.org@evil.com/', 'https://openipc.org:8443/', 'https://sub.openipc.org/',
    'https://github.com/OpenIPCevil/x', 'https://github.com/evil/OpenIPC', 'https://github.com/OpenIPC/../evil',
    'https://github.com/OpenIPC/%2e%2e/evil', 'https://github.com/OpenIPC/..\\evil', 'www.evil.com',
    'javascript://openipc.org/%0aalert(1)', 'ftp://openipc.org/', 'https://',
  ])('%s is text', (link) => {
    expect(hasForeignLink(`see ${link}`)).toBe(true);
    expect(pieces(`see ${link}`)).toEqual([{ text: `see ${link}` }]);
  });

  test('plain text is itself', () => {
    expect(pieces('PTZ\n2.8 mm, openipc.org')).toEqual([{ text: 'PTZ\n2.8 mm, openipc.org' }]);
    expect(pieces('')).toEqual([]);
  });
});
