package wallstars

import "testing"

// The same links as frontend/apps/site/src/lib/own-links.test.ts.
func TestOnlyTheProjectsOwnLinks(t *testing.T) {
	for _, ok := range []string{
		"no links, just 2.8 mm and openipc.org",
		"https://openipc.org/cameras/boards/x?a=1#b", "(https://openipc.ru).",
		"https://github.com/OpenIPC/firmware/issues/1", "https://github.com/openipc",
		"HTTPS://OPENIPC.ORG/",
	} {
		if _, err := cleanAbout("see " + ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"http://openipc.org/", "https://openipc.com/", "https://openipc.org.evil.com/", "https://evil.com/https://openipc.org/",
		"https://openipc.org@evil.com/", "https://openipc.org:8443/", "https://sub.openipc.org/",
		"https://github.com/OpenIPCevil/x", "https://github.com/evil/OpenIPC", "https://github.com/OpenIPC/../evil",
		"https://github.com/OpenIPC/%2e%2e/evil", `https://github.com/OpenIPC/..\evil`, "www.evil.com",
		"javascript://openipc.org/%0aalert(1)", "ftp://openipc.org/", "https://",
		"https://openipc.org/a\u00a0https://evil.example", "https://openipc.org/a\ufeffhttps://evil.example",
	} {
		if _, err := cleanAbout("see " + bad); err != ErrAboutLink {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
