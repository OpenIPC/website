package reports

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// MaxYAML bounds ipctool's output. A real one is 2-6 KB; the sensor's LVDS
// sync codes are the longest part.
const MaxYAML = 256 << 10

// Facts is what a report's YAML says about the board, for matching it to the
// catalogue and listing it.
type Facts struct {
	ChipVendor  string `json:"chip_vendor,omitempty"`
	ChipModel   string `json:"chip_model,omitempty"`
	Sensor      string `json:"sensor,omitempty"`
	FlashID     string `json:"flash_id,omitempty"`
	FlashName   string `json:"flash_name,omitempty"`
	FlashSize   string `json:"flash_size,omitempty"`
	BoardVendor string `json:"board_vendor,omitempty"`
	BoardModel  string `json:"board_model,omitempty"`
	MainApp     string `json:"main_app,omitempty"`
	// Partition hashes as ipctool prints them (the first 8 hex digits of a
	// partition's sha1), by name; equal hashes mean identical partitions.
	Partitions map[string]string `json:"partitions,omitempty"`

	// The board's identifiers. Never stored as they are and never served:
	// Identify keys them (IDHashes) and Redact replaces them.
	MAC     string `json:"-"`
	DieID   string `json:"-"`
	CloudID string `json:"-"` // board.cloudId (Xiongmai)
	ChipID  string `json:"-"` // board.chip-id (SigmaStar boards)

	// The values a repeated key held before its last one: never read as the
	// board's, but still in the document, so still redacted.
	shadowed []Identifier
	// The document as read, for what Identify finds in its text rather than
	// its keys (an XM version string in firmware:).
	doc string
}

// Parse reads ipctool's output: the YAML as printed, or with whatever a
// shell printed around it (extutils' "installed as remote GitHub plugin",
// a prompt, a trailing newline). It needs a chip section; everything else
// is optional, because ipctool drops a section it could not fill.
func Parse(raw string) (string, Facts, error) {
	doc := Clean(raw)
	var f Facts
	if doc == "" {
		return "", f, errors.New("the report has no ipctool output: it needs at least the chip: section")
	}
	if len(doc) > MaxYAML {
		return "", f, fmt.Errorf("ipctool's output is larger than %d KB", MaxYAML>>10)
	}
	var y struct {
		Chip struct {
			Vendor string `yaml:"vendor"`
			Model  string `yaml:"model"`
			ID     string `yaml:"id"`
		} `yaml:"chip"`
		Board    map[string]any `yaml:"board"`
		Ethernet struct {
			MAC string `yaml:"mac"`
		} `yaml:"ethernet"`
		ROM []struct {
			Type string `yaml:"type"`
			Size string `yaml:"size"`
			Chip struct {
				Name string `yaml:"name"`
				ID   string `yaml:"id"`
			} `yaml:"chip"`
			Partitions []struct {
				Name string `yaml:"name"`
				SHA1 string `yaml:"sha1"`
			} `yaml:"partitions"`
		} `yaml:"rom"`
		Firmware map[string]any `yaml:"firmware"`
		Sensors  []struct {
			Vendor string `yaml:"vendor"`
			Model  string `yaml:"model"`
		} `yaml:"sensors"`
	}
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(doc), &node); err != nil {
		return "", f, fmt.Errorf("ipctool's output does not read as YAML: %v", err)
	}
	shadowed := idValues(&node)
	lastKeyWins(&node)
	if err := node.Decode(&y); err != nil {
		return "", f, fmt.Errorf("ipctool's output does not read as YAML: %v", err)
	}
	if y.Chip.Model == "" && y.Chip.Vendor == "" {
		return "", f, errors.New("the report has no chip: section; send ipctool's whole output")
	}
	f.ChipVendor, f.ChipModel, f.DieID = y.Chip.Vendor, y.Chip.Model, y.Chip.ID
	f.MAC = y.Ethernet.MAC
	f.BoardVendor = str(y.Board["vendor"])
	for _, k := range []string{"model", "param"} {
		if v := str(y.Board[k]); v != "" {
			f.BoardModel = v
			break
		}
	}
	// Both can be present, with different values: each is redacted.
	f.CloudID = str(y.Board["cloudId"])
	f.ChipID = str(y.Board["chip-id"])
	f.MainApp = str(y.Firmware["main-app"])
	f.shadowed, f.doc = shadowed, doc
	if len(y.Sensors) > 0 {
		f.Sensor = strings.TrimSpace(y.Sensors[0].Vendor + " " + y.Sensors[0].Model)
	}
	if len(y.ROM) > 0 {
		r := y.ROM[0]
		f.FlashID, f.FlashName, f.FlashSize = r.Chip.ID, r.Chip.Name, r.Size
		for _, p := range r.Partitions {
			if p.SHA1 != "" {
				if f.Partitions == nil {
					f.Partitions = map[string]string{}
				}
				f.Partitions[p.Name] = p.SHA1
			}
		}
	}
	return doc, f, nil
}

// idPaths are where ipctool prints the board's identifiers.
var idPaths = []struct {
	name string
	path []string
}{
	{"mac", []string{"ethernet", "mac"}},
	{"die_id", []string{"chip", "id"}},
	{"cloud_id", []string{"board", "cloudId"}},
	{"chip_id", []string{"board", "chip-id"}},
}

// idValues lists every value the identifiers' keys hold, a repeated key's
// earlier ones included, as written in the document.
func idValues(n *yaml.Node) []Identifier {
	var out []Identifier
	for _, p := range idPaths {
		for _, v := range scalarsAt(n, p.path) {
			out = append(out, Identifier{p.name, v})
		}
	}
	return out
}

func scalarsAt(n *yaml.Node, path []string) []string {
	if n.Kind == yaml.DocumentNode {
		var out []string
		for _, c := range n.Content {
			out = append(out, scalarsAt(c, path)...)
		}
		return out
	}
	if len(path) == 0 {
		if n.Kind == yaml.ScalarNode {
			return []string{n.Value}
		}
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return nil
	}
	var out []string
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == path[0] {
			out = append(out, scalarsAt(n.Content[i+1], path[1:])...)
		}
	}
	return out
}

// lastKeyWins drops all but the last of a mapping's repeated keys, in place.
// ipctool repeats one on SigmaStar boards -- board.model, the SoC board's name
// and then the vendor's -- and the YAML decoder refuses a repeated key. The
// document stored is the one sent; only what is read from it changes.
func lastKeyWins(n *yaml.Node) {
	if n.Kind == yaml.MappingNode {
		last := map[string]int{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			last[n.Content[i].Value] = i
		}
		kept := n.Content[:0]
		for i := 0; i+1 < len(n.Content); i += 2 {
			if last[n.Content[i].Value] == i {
				kept = append(kept, n.Content[i], n.Content[i+1])
			}
		}
		n.Content = kept
	}
	for _, c := range n.Content {
		lastKeyWins(c)
	}
}

func str(v any) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

var topKey = regexp.MustCompile(`^[a-z][a-z0-9_-]*:`)

// Clean cuts ipctool's document out of what a terminal captured: from the
// first top-level key (after a "---" if there is one) to the end, with
// carriage returns and trailing blanks gone. "" when there is no document.
func Clean(raw string) string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.TrimPrefix(raw, "\ufeff")
	lines := strings.Split(raw, "\n")
	start := -1
	for i, l := range lines {
		if strings.TrimRight(l, " \t") == "---" {
			start = i + 1
			break
		}
	}
	if start < 0 {
		start = 0
	}
	for start < len(lines) && !topKey.MatchString(lines[start]) {
		start++
	}
	if start >= len(lines) {
		return ""
	}
	// The document ends where a line is neither indented, a list item nor a
	// top-level key: the shell's prompt after ipctool exited.
	end := start + 1
	for end < len(lines) {
		l := lines[end]
		if l != "" && l[0] != ' ' && l[0] != '-' && l[0] != '\t' && !topKey.MatchString(l) {
			break
		}
		end++
	}
	doc := strings.Join(lines[start:end], "\n")
	doc = strings.TrimRight(doc, " \t\n\x00")
	if !strings.Contains("\n"+doc, "\nchip:") {
		return ""
	}
	return doc + "\n"
}

// Identifier is one of the values that single out one physical board.
type Identifier struct {
	Name  string // mac, die_id, cloud_id
	Value string
}

// Identifiers lists the board's identifiers, as found, then any other value
// a repeated key held, each once. A name can appear twice: Redact replaces
// every one, IDHashes keys the first.
func (f Facts) Identifiers() []Identifier {
	var out []Identifier
	seen := map[Identifier]bool{}
	for _, id := range append([]Identifier{{"mac", f.MAC}, {"die_id", f.DieID}, {"cloud_id", f.CloudID}, {"chip_id", f.ChipID}}, f.shadowed...) {
		// Shorter than six characters is not an identifier, and replacing it
		// everywhere would take the document apart with it.
		v := strings.TrimSpace(id.Value)
		if len(v) < 6 || zeroish(v) || seen[Identifier{id.Name, strings.ToLower(v)}] {
			continue
		}
		seen[Identifier{id.Name, strings.ToLower(v)}] = true
		out = append(out, Identifier{id.Name, v})
	}
	return out
}

// zeroish: an all-zero or all-F value identifies nothing.
func zeroish(v string) bool {
	s := strings.ToLower(strings.NewReplacer(":", "", "-", "", "0x", "").Replace(v))
	return strings.Trim(s, "0") == "" || strings.Trim(s, "f") == ""
}

// Keyed hashes an identifier with the database's report key: the same board
// gives the same value in every report, and the value gives nothing back.
func Keyed(key, name, value string) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte(name + "\x00" + strings.ToLower(strings.TrimSpace(value))))
	return hex.EncodeToString(m.Sum(nil))[:16]
}

// IDHashes is id_hashes: each identifier, keyed. An Anyka's chip.id is
// left out: ipctool prints the chip's ID register there (0x2016...), the
// same in every chip of the family, so keying it would make every Anyka
// camera one board. It is still redacted, like any value under that key.
func (f Facts) IDHashes(key string) map[string]string {
	out := map[string]string{}
	for _, id := range f.Identifiers() {
		if id.Name == "die_id" && f.anyka() {
			continue
		}
		if _, ok := out[id.Name]; !ok {
			out[id.Name] = Keyed(key, id.Name, id.Value)
		}
	}
	return out
}

// anyka: the chip is an Anyka, by its vendor or, when ipctool printed none,
// its model (AK3918EV300, AK39EV330).
func (f Facts) anyka() bool {
	return strings.EqualFold(f.ChipVendor, "Anyka") || strings.HasPrefix(strings.ToUpper(f.ChipModel), "AK")
}

// Redact replaces every spelling of the board's identifiers in text --
// ipctool's YAML, a boot log, a U-Boot environment -- with a placeholder
// naming its keyed hash, so the public copy still shows that two reports
// come from one board. A MAC is found with any separator or none -- colons,
// hyphens, dots, Cisco's 0012.3456.789a -- in either case.
//
// A MAC written as six colon- or hyphen-separated pairs is replaced even when
// ipctool's output did not name it: a boot log or a U-Boot environment sent
// without ipctool (to a catalogue board, or with a new camera's photos)
// carries its ethaddr all the same. So, too, every value the text itself
// names as the camera's vendor-cloud identity (textIdentifiers): a stock
// Xiongmai log prints its cloud serial a dozen times, a UBIA one its gUID
// (r-7tb674nu, r-sfbcnir8). A Hikvision serial is replaced whole, its model
// and date with it, under the hash of its last nine characters: they are what
// is the camera's, and all some lines print.
//
// What a text names as a secret -- the owner's Wi-Fi network and password,
// a Gwell camera's P2P keys and passwords, a cloud's temporary credentials
// (secretForms) -- is taken out, a mark naming only its kind in its place.
func Redact(text string, f Facts, key string) string {
	text = redactSecrets(text)
	ids := f.Identifiers()
	hik := map[string]string{}
	for _, id := range textIdentifiers(text) {
		if id.Name == "hik_serial" {
			v := strings.ToUpper(id.Value)
			hik[v] = "<hik_serial:" + Keyed(key, id.Name, v) + ">"
			continue
		}
		if !slices.ContainsFunc(ids, func(o Identifier) bool { return sameIdentifier(o.Value, id.Value) }) {
			ids = append(ids, id)
		}
	}
	// The serial may reach here as ipctool's cloud ID too: it is one
	// identifier, and only this way are its NUL spellings found.
	ids = slices.DeleteFunc(ids, func(o Identifier) bool { _, ok := hik[strings.ToUpper(o.Value)]; return ok })
	text = hikSerial.ReplaceAllStringFunc(text, func(m string) string {
		if mark, ok := hik[strings.ToUpper(hikSerial.FindStringSubmatch(m)[1])]; ok {
			return mark
		}
		return m
	})
	text = redactHikTails(text, hik)
	// Longest first: a value that holds another is replaced whole.
	slices.SortStableFunc(ids, func(a, b Identifier) int { return len(b.Value) - len(a.Value) })
	for _, id := range ids {
		mark := "<" + id.Name + ":" + Keyed(key, id.Name, id.Value) + ">"
		// A Xiongmai serial is sixteen hex digits and four letters, and the
		// firmware glues the letters to what follows ("SN:...xdjhd_common_init"):
		// the digits are the camera's, and the letters go with them.
		if head := xmHead(id.Value); id.Name == "cloud_id" && head != "" {
			text = regexp.MustCompile(`(?i)`+head+`[0-9a-z]*`).ReplaceAllString(text, mark)
			continue
		}
		text = spellings(id).ReplaceAllString(text, mark)
	}
	text = redactUUIDNodes(text, key)
	text = namedBareMAC.ReplaceAllStringFunc(text, func(m string) string {
		g := namedBareMAC.FindStringSubmatchIndex(m)
		var parts []string
		for i := g[2]; i < g[3]; i += 2 {
			parts = append(parts, strings.ToLower(m[i:i+2]))
		}
		mac := strings.Join(parts, ":")
		if zeroish(mac) {
			return m
		}
		return m[:g[2]] + "<mac:" + Keyed(key, "mac", mac) + ">"
	})
	for _, m := range anyMAC {
		text = replaceMACs(text, m.re, m.sep, func(s string) string {
			s = strings.ToLower(s)
			return strings.NewReplacer("-", ":", "%3a", ":").Replace(s)
		}, key)
	}
	return replaceMACs(text, hexByteMAC, ":", hexByteNorm, key)
}

var anyMAC = []struct {
	re  *regexp.Regexp
	sep string
}{
	{regexp.MustCompile(`(?i)\b(?:[0-9a-f]{2}:){5}[0-9a-f]{2}\b`), ":"},
	{regexp.MustCompile(`(?i)\b(?:[0-9a-f]{2}-){5}[0-9a-f]{2}\b`), "-"},
	// Percent-encoded in a URL's query: a Rostelecom camera's updater asks
	// for ...&mac_address=e4%3Af1%3A...
	{regexp.MustCompile(`(?i)\b(?:[0-9a-f]{2}%3a){5}[0-9a-f]{2}\b`), "%3a"},
}

// namedBareMAC is a MAC as twelve hex digits with no separator, which only
// the name before it tells from any other number: a Sunniwell camera's
// "---------mac-------<mac>" and "macID <mac> Match SUCCESS." (r-km7w3b8i),
// or "MAC Address: <mac>".
var namedBareMAC = regexp.MustCompile(`(?i)\bmac(?:[ \t_]?(?:id|addr(?:ess)?))?[ \t:=_-]*([0-9a-f]{12})\b`)

// uuidNode is a UUID, its node -- a version 1 UUID's last twelve digits are
// the MAC of who made it -- in a group.
var uuidNode = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}([0-9a-f]{12})\b`)

// redactUUIDNodes takes out of a UUID the MAC the text itself names, as
// "uuid is ...-<mac> and mac = <mac>" does (r-4s8ue3kz). Any other node is
// left: a Bluetooth service's or a partition type's is the same everywhere,
// version 1 too, and nothing but the MAC named beside it tells them apart.
func redactUUIDNodes(text, key string) string {
	if !uuidNode.MatchString(text) {
		return text
	}
	named := map[string]bool{}
	for _, m := range namedBareMAC.FindAllStringSubmatch(text, -1) {
		named[strings.ToLower(m[1])] = true
	}
	name := func(re *regexp.Regexp, sep string, norm func(string) string) {
		for _, at := range re.FindAllStringIndex(text, -1) {
			if groupsBefore(text[:at[0]], sep)+groupsAfter(text[at[1]:], sep) >= 2 {
				continue // part of something longer, as in replaceMACs
			}
			mac := norm(text[at[0]:at[1]])
			named[strings.NewReplacer(":", "", "-", "", "%3a", "").Replace(mac)] = true
		}
	}
	for _, m := range anyMAC {
		name(m.re, m.sep, strings.ToLower)
	}
	name(hexByteMAC, ":", hexByteNorm)
	return uuidNode.ReplaceAllStringFunc(text, func(m string) string {
		node := strings.ToLower(m[len(m)-12:])
		if !named[node] || zeroish(node) {
			return m
		}
		var parts []string
		for i := 0; i < 12; i += 2 {
			parts = append(parts, node[i:i+2])
		}
		return m[:len(m)-12] + "<mac:" + Keyed(key, "mac", strings.Join(parts, ":")) + ">"
	})
}

// hexByteMAC is a MAC as a driver prints its bytes, each with its 0x and no
// leading zero: AltoBeam's "efuse data is [...,0x0,0x12:0x41:0x7:...]".
var hexByteMAC = regexp.MustCompile(`(?i)\b0x[0-9a-f]{1,2}(?::0x[0-9a-f]{1,2}){5}\b`)

// hexByteNorm is such a MAC as any other is written: 0x2:0x12:... is 02:12:...
func hexByteNorm(s string) string {
	var b []string
	for _, p := range strings.Split(strings.ToLower(s), ":") {
		p = strings.TrimPrefix(p, "0x")
		if len(p) == 1 {
			p = "0" + p
		}
		b = append(b, p)
	}
	return strings.Join(b, ":")
}

// replaceMACs replaces what re finds with its MAC's mark, the MAC spelled
// as norm spells it. Six groups the same separator joins to two more
// groups, before them, after them or one each side, are part of something
// longer -- a Dahua hardware ID, IPC-X-Lexus:01:02:02:23:21:00:01:00:... --
// and no MAC. One more group alone is not enough: a MAC is written with a
// port after it (00:12:41:ab:cd:ef:8080).
func replaceMACs(text string, re *regexp.Regexp, sep string, norm func(string) string, key string) string {
	idx := re.FindAllStringIndex(text, -1)
	if idx == nil {
		return text
	}
	var b strings.Builder
	last := 0
	for _, m := range idx {
		s := text[m[0]:m[1]]
		if zeroish(norm(s)) || groupsBefore(text[:m[0]], sep)+groupsAfter(text[m[1]:], sep) >= 2 {
			continue
		}
		b.WriteString(text[last:m[0]])
		b.WriteString("<mac:" + Keyed(key, "mac", norm(s)) + ">")
		last = m[1]
	}
	b.WriteString(text[last:])
	return b.String()
}

// macGroup is one more group of such a run: up to four hex digits (a Dahua
// ID has 2D0 and 200 among its pairs), with a 0x or without.
var macGroup = regexp.MustCompile(`(?i)^(?:0x)?[0-9a-f]{1,4}$`)

// groupsBefore is how many groups, up to two, the separator joins to the
// end of head; groupsAfter, to the start of tail.
func groupsBefore(head string, sep string) int {
	n := 0
	for ; n < 2 && len(head) >= len(sep) && strings.EqualFold(head[len(head)-len(sep):], sep); n++ {
		head = head[:len(head)-len(sep)]
		i := len(head)
		for i > 0 && isAlnum(head[i-1]) {
			i--
		}
		if !macGroup.MatchString(head[i:]) {
			break
		}
		head = head[:i]
	}
	return n
}

func groupsAfter(tail string, sep string) int {
	n := 0
	for ; n < 2 && len(tail) >= len(sep) && strings.EqualFold(tail[:len(sep)], sep); n++ {
		tail = tail[len(sep):]
		i := 0
		for i < len(tail) && isAlnum(tail[i]) {
			i++
		}
		if !macGroup.MatchString(tail[:i]) {
			break
		}
		tail = tail[i:]
	}
	return n
}

func isAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// A secretForm is a secret as firmware or a pasted configuration prints it:
// group i of re is a value of the kind names[i].
type secretForm struct {
	re    *regexp.Regexp
	names []string
}

// secretForms are the secrets a text names: the owner's, or the camera's
// keys to its cloud. None is a board's identity, so none is keyed -- a hash
// would say only that two reports share a password -- and each is taken out
// with a mark naming its kind (<wifi_password>).
var secretForms = []secretForm{
	// A Gwell (Yoosee) camera's network as it reads its settings: "Init
	// SSID=<net> , EncType=2, Password=<password> ", the password to the end
	// of the line, spaces and all.
	{regexp.MustCompile(`(?m)\bSSID=([^\r\n]*?)\s*,\s*EncType=\d+\s*,\s*Password=([^\r\n]*?)[ \t]*$`), []string{"wifi_ssid", "wifi_password"}},
	// A Jooan camera's network as it connects, the name and the password
	// XORed with a constant and printed in hex, "security=WPA-PSK [<net>]
	// [<password>]", then plainly, "wifi ssid(<net>) (<password>) secrity(",
	// and what it scans, "ssid:(<net>) mac:(" (r-t2uz8x6m).
	{regexp.MustCompile(`\bsecurity=[^\s\[\]]*\s*\[([0-9A-Fa-f]+)\]\s*\[([0-9A-Fa-f]*)\]`), []string{"wifi_ssid", "wifi_password"}},
	{regexp.MustCompile(`\bwifi ssid\(([^\r\n]*?)\) \(([^\r\n]*?)\) secrity\(`), []string{"wifi_ssid", "wifi_password"}},
	{regexp.MustCompile(`\bssid:(\([^\r\n]*?\)) mac:\(`), []string{"wifi_ssid"}},
	// wpa_supplicant's and hostapd's ssid="<net>", psk="<passphrase>" or
	// psk=<64 hex digits>, wpa_passphrase=, sae_password=; and a network as
	// a Wi-Fi driver or iwconfig names it (ssid:<net>, SSID:"<net>",
	// ESSID:"<net>"). A bssid is a MAC, and redacted as one. A quoted value
	// runs past an escaped quote (\").
	{regexp.MustCompile(`(?i)\be?ssid["']?\s*[:=]\s*"((?:[^"\\\r\n]|\\.)+)"`), []string{"wifi_ssid"}},
	{regexp.MustCompile(`(?i)\be?ssid["']?\s*[:=][ \t]*([^\s"',<][^\s"',]*)`), []string{"wifi_ssid"}},
	// wpa_supplicant's SME quotes it singly, "(SSID='<net>' freq=2447
	// MHz)", and an AltoBeam driver in brackets, "authen:(...),ssid(<net>)"
	// (r-s3mztw34).
	{regexp.MustCompile(`(?i)\be?ssid\s*[:=]\s*'((?:[^'\\\r\n]|\\.)+)'`), []string{"wifi_ssid"}},
	{regexp.MustCompile(`(?i)\bssid\(([^()\r\n]+)\)`), []string{"wifi_ssid"}},
	{regexp.MustCompile(`(?i)\b(?:wpa_)?(?:psk|passphrase)["']?\s*[:=]\s*"((?:[^"\\\r\n]|\\.)+)"`), []string{"wifi_password"}},
	{regexp.MustCompile(`(?i)\b(?:wpa_)?psk\s*[:=]\s*([0-9a-f]{64})\b`), []string{"wifi_password"}},
	{regexp.MustCompile(`(?im)\b(?:wpa_passphrase|sae_password)[ \t]*=[ \t]*([^"\s<][^\r\n]*?)[ \t]*$`), []string{"wifi_password"}},
	// A Gwell camera's P2P keys, in decimal and in hex: "P2P: ID=<id>,
	// R1=0x..., R2=0x... id=0x...", "sChipInfo.dwR1=...", "pcfg->devR2=...".
	// Upper case only: an oops names its registers r1 and r2.
	{regexp.MustCompile(`\bR2\s*[:=]\s*\w+,?\s+id\s*[:=]\s*(0x[0-9a-fA-F]+|\d+)\b`), []string{"p2p_key"}},
	{regexp.MustCompile(`\b(?:dw|dev)?R[12]\s*[:=]\s*(0x[0-9a-fA-F]{4,}|\d{5,})\b`), []string{"p2p_key"}},
	// And the passwords its app is let in with: "passwdGuest = <n>",
	// "pwdHost=<n>", "encodepwdGuest=<n>", "dwPW=<n>".
	{regexp.MustCompile(`(?i)\b(?:encode)?(?:passwd|pwd)(?:super|guest|host)\s*[:=]\s*(\d+)`), []string{"p2p_password"}},
	{regexp.MustCompile(`\bdwPW\s*[:=]\s*(\d+)`), []string{"p2p_password"}},
	// A cloud's temporary credentials (a Gwell camera's object storage, as
	// its server hands them over), in JSON or as key=value, and the
	// signature the camera asks for them with.
	{regexp.MustCompile(`(?i)\b(?:accessKeyId|accessKeySecret|secretAccessKey|sessionToken|securityToken|secretId|secretKey|callbackToken|tmpSecretId|tmpSecretKey)["']?\s*[:=]\s*["']?([^"'\s,&}<]{4,})`), []string{"cloud_credential"}},
	{regexp.MustCompile(`(?i)\bgetCredential\?(?:[^\s&]*&)*?source=([^&\s<]+)`), []string{"cloud_credential"}},
}

// redactSecrets takes out what secretForms find, and a value long enough to
// be no common word wherever else the text repeats it. An empty value, or
// zeros ("passwdSuper = 0"), is left as it is: there is nothing in it.
func redactSecrets(text string) string {
	again := map[string]string{}
	for _, f := range secretForms {
		idx := f.re.FindAllStringSubmatchIndex(text, -1)
		if idx == nil {
			continue
		}
		var b strings.Builder
		last := 0
		for _, m := range idx {
			for g, name := range f.names {
				s, e := m[2+2*g], m[3+2*g]
				if s < last {
					continue
				}
				v := text[s:e]
				if strings.TrimSpace(v) == "" || strings.Trim(v, "0") == "" {
					continue
				}
				b.WriteString(text[last:s])
				b.WriteString("<" + name + ">")
				last = e
				if len(v) >= 8 {
					again[v] = name
				}
			}
		}
		b.WriteString(text[last:])
		text = b.String()
	}
	vs := make([]string, 0, len(again))
	for v := range again {
		vs = append(vs, v)
	}
	// Longest first: a value that holds another is replaced whole.
	slices.SortFunc(vs, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	for _, v := range vs {
		text = strings.ReplaceAll(text, v, "<"+again[v]+">")
	}
	return text
}

func spellings(id Identifier) *regexp.Regexp {
	v := strings.TrimSpace(id.Value)
	if id.Name == "mac" {
		hexd := strings.NewReplacer(":", "", "-", "", ".", "").Replace(v)
		if len(hexd) == 12 {
			var parts []string
			for i := 0; i < 12; i += 2 {
				parts = append(parts, regexp.QuoteMeta(hexd[i:i+2]))
			}
			return regexp.MustCompile(`(?i)` + strings.Join(parts, `[:.-]?`))
		}
	}
	v = strings.TrimPrefix(strings.TrimPrefix(v, "0x"), "0X")
	return regexp.MustCompile(`(?i)(?:0x)?` + regexp.QuoteMeta(v))
}

// cloudKeys are the names firmware prints a camera's vendor-cloud identity
// under -- the ID its app is paired by, which anyone who reads it can pair
// or impersonate it with: Xiongmai's uuid, authcode and SerialNumber, UBIA's
// gUID, HiChip's hichipuuid, the P2P DIDs of the HY and ThroughTek stacks.
// A value is taken only with a digit in it, six to sixty-four characters,
// so "uuid[%s]", "SN: none" or "uuid : General" are left as they are.
var cloudKeys = regexp.MustCompile(`(?i)\b(uuid|guid|authcode|serialnumber|newversionsn|oldversionsn|cloud_?id|sn|hichipuuid|p2p\w{0,8}(?:did|uid)|did)\b["']?\s*(?:[:=]\s*\[?|\[)\s*["']?([A-Za-z0-9][A-Za-z0-9_-]{5,63})`)

// secretKeys are values a stock firmware prints beside its cloud ID: a
// Xiongmai log's CapsCenter message (the per-camera crypto number, DevInfo's
// key and data), and a Tange camera's key ("uuid=<id>, key=<key>",
// "Get sn:<id>,<key>").
var secretKeys = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\buuid=[A-Za-z0-9_-]{6,64},\s*key=([A-Za-z0-9+/=_-]{6,128})`),
	regexp.MustCompile(`(?i)\bsn:[A-Za-z0-9_-]{6,64},\s*([A-Za-z0-9+/=_-]{6,128})`),
	regexp.MustCompile(`(?i)"CloudCryNum"\s*:\s*"([^"]{6,128})"`),
	regexp.MustCompile(`(?i)"DevInfo"\s*:\s*\{[^}]*?"Data"\s*:\s*"([^"]{6,128})"`),
	regexp.MustCompile(`(?i)"DevInfo"\s*:\s*\{[^}]*?"Key"\s*:\s*"([^"]{6,128})"`),
	// A TRASSIR's per-camera licence, in its environment and in its log. Hex
	// only: "license 'PROPRIETARY'" and "license authorize" are the kernel's
	// and the firmware's own words.
	regexp.MustCompile(`(?i)\blicense["']?\s*[:=]\s*["']?([0-9a-f]{16,128})\b`),
	// A Reolink's key to its Uid. Four characters on the units seen, so
	// shorter than the keys above.
	regexp.MustCompile(`<Uidkey>([A-Za-z0-9_-]{4,64})</Uidkey>`),
	regexp.MustCompile(`\bSp_init\[Uidkey\]\s*=\s*\[([A-Za-z0-9_-]{4,64})\]`),
	// A Tuya camera's key to its UUID, as its U-Boot environment holds it
	// beside the UUID (AUTHKEY=, r-6gvwnqed).
	regexp.MustCompile(`(?i)\bauthkey["']?\s*[:=]\s*["']?([A-Za-z0-9]{16,64})\b`),
	// A Tange Cloud camera's key, the second half of /config/tange_sn.txt
	// (r-7zfidjfk), as a text quotes the file.
	tangeKey,
}

// deviceForms are the cloud ID of makers whose IDs are no Xiongmai serial, so
// a value is replaced whole, under its own name: one that happens to start
// like a Xiongmai serial must not lose only its head. They are a TRASSIR's
// serialno and the argument it starts its cloud client with, and a Reolink's
// Uid, as its static parameters hold it and as it prints it. A bare uid= is
// left alone: a kernel prints one for every PHY.
var deviceForms = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bserialno["']?\s*[:=]\s*["']?([A-Za-z0-9][A-Za-z0-9_-]{5,63})`),
	regexp.MustCompile(`--device_id\s+([A-Za-z0-9][A-Za-z0-9_-]{5,63})`),
	regexp.MustCompile(`<Uid>([A-Za-z0-9_-]{6,64})</Uid>`),
	regexp.MustCompile(`\bSp_init\[Uid\]\s*=\s*\[([A-Za-z0-9_-]{6,64})\]`),
	// A Dahua's serials in its U-Boot environment, a line each: the board's
	// (BSN=) and the camera's (ID=), which its P2P cloud knows it by
	// (r-6gvwnqed). Only as a whole line: a log prints "ID=" for much else.
	// A board serial as short as eight, as the backup check reads it.
	regexp.MustCompile(`(?m)^BSN=([A-Za-z0-9]{8,32})[ \t]*\r?$`),
	regexp.MustCompile(`(?m)^ID=([A-Za-z0-9]{10,32})[ \t]*\r?$`),
	// Or quoted as code in a Markdown write-up, "- `BSN=...`, `ID=...`"
	// (r-rzb4byak's REPORT.md): the backticks fence the value as a line does.
	regexp.MustCompile("`BSN=([A-Za-z0-9]{8,32})`"),
	regexp.MustCompile("`ID=([A-Za-z0-9]{10,32})`"),
	// A TP-Link's cloud identity: its device ID (40 hex digits) and hardware
	// ID (32), as its identity block and what is read out of it name them
	// (deviceId, dev_id, hwId; r-zia9bn65).
	regexp.MustCompile(`(?i)\b(?:dev(?:ice)?_?id|hw_?id)["']?\s*[:=]\s*["']?([0-9a-f]{32,40})\b`),
	// A JCO camera's cloud identity in its U-Boot environment, as a line of
	// its own and again in bootargs: device_id (eleven digits) and devinfo,
	// the per-unit string its HDXP2P cloud checks ("jco" and some fifty
	// letters and digits; r-8dms3edt). Ten characters at least, so a
	// driver's "device_id=3" is no identifier; ended by a NUL too, as the
	// environment's raw bytes end each entry.
	regexp.MustCompile(`(?m)\bdevice_id=([A-Za-z0-9]{10,64})(?:[ \t\x00]|\r?$)`),
	regexp.MustCompile(`\bdevinfo=([A-Za-z0-9]{24,128})\b`),
	// A serial a text names as one: "serial 2000...", "dot_serial_num:
	// \"2000...\"", "Serial number: ...". Ten characters at least, with a
	// digit: "serial8250" and "serial console" are the kernel's. A suffix
	// after a hyphen or an underscore is the serial's too, and goes with it.
	regexp.MustCompile(`(?i)\b(?:dot_?)?serial(?:[ _]?num(?:ber)?|[ _]?no)?["']?(?:\s*[:=]\s*|[ \t]+)["']?([A-Za-z0-9]{10,32}(?:[_-][A-Za-z0-9]+)*)\b`),
	// A Tange Cloud camera's serial, the first half of /config/tange_sn.txt
	// (its key, the second, is in secretKeys). Its logs name it ("Get
	// sn:", "uuid=") and cloudKeys has those; the file names nothing.
	tangeSerial,
}

// tangeSerial and tangeKey: /config/tange_sn.txt, a Tange Cloud camera's
// "<SN>,<key>" on a line of its own with neither named. A text quotes the
// file whole; a flash dump splits it into JFFS2 fragments whose ends look
// like a line's, so the backup check knows the file by its name instead
// (backupscan.go) and leaves these two out.
var (
	tangeSerial = regexp.MustCompile(`(?m)^([A-Z0-9]{8,20}),[A-Za-z0-9]{24,64}[ \t]*\r?$`)
	tangeKey    = regexp.MustCompile(`(?m)^[A-Z0-9]{8,20},([A-Za-z0-9]{24,64})[ \t]*\r?$`)
)

// apName is the access point a camera opens for pairing, named after its
// cloud ID (UBIA's UCon_ and the first characters of the gUID).
var apName = regexp.MustCompile(`\bAP:\s*([A-Za-z]+_[A-Za-z0-9]{4,32})`)

// hikSerial is a Hikvision serial as prtHardInfo prints it: the model, the
// date it was made, four letters, and nine characters that are the camera's
// (DS-2CD2423G0-I20201024AAWRE12345678).
var hikSerial = regexp.MustCompile(`(?i)\b(?:i?DS|IPC)-[A-Z0-9/+()-]{3,40}?20\d{6}[A-Z]{4}([A-Z0-9]{9})\b`)

// hikShort is those nine characters alone, as a stock Hikvision log names
// them: its DSP's watermark line ("ext_tag X,sn E12345678"), which prints
// them from a fixed field, with NUL bytes among them ("E\0\012345678").
var hikShort = regexp.MustCompile(`(?i)\bext_tag\s+\S+?,\s*sn\s+((?:[A-Z0-9]\x00*){8}[A-Z0-9])\b`)

// hikRun is a run of letters and digits, NUL bytes among them.
var hikRun = regexp.MustCompile(`[0-9A-Za-z][0-9A-Za-z\x00]*`)

const hikTail = 9

// redactHikTails replaces each serial's nine characters, NUL bytes among them
// or not, in one pass over the text: a file can name a serial a line, and one
// expression each would rescan it for every one of them.
func redactHikTails(text string, marks map[string]string) string {
	if len(marks) == 0 {
		return text
	}
	return hikRun.ReplaceAllStringFunc(text, func(run string) string {
		plain := strings.ReplaceAll(run, "\x00", "")
		upper := strings.ToUpper(plain)
		var b strings.Builder
		found := false
		for i := 0; i < len(plain); {
			if i+hikTail <= len(plain) {
				if mark, ok := marks[upper[i:i+hikTail]]; ok {
					b.WriteString(mark)
					i += hikTail
					found = true
					continue
				}
			}
			b.WriteByte(plain[i])
			i++
		}
		if !found {
			return run
		}
		return b.String()
	})
}

// xmSerial is a Xiongmai cloud serial: its sixteen hex digits, then letters.
var xmSerial = regexp.MustCompile(`(?i)^([0-9a-f]{16})[0-9a-z]{4}`)

// textIdentifiers is what the text itself names as the camera's identity.
// Spellings of one Xiongmai serial -- the firmware's output interleaves, and
// a line can carry it mangled -- are one identifier: the spelling the text
// prints most.
func textIdentifiers(text string) []Identifier {
	var out []Identifier
	seen := map[string]int{}
	add := func(name, v string) {
		if !plausibleIdentifier(name, v) {
			return
		}
		k := strings.ToLower(v)
		if head := xmHead(v); head != "" && name == "cloud_id" {
			k = strings.ToLower(head)
		}
		if i, ok := seen[k]; ok {
			if name == "hik_serial" {
				out[i].Name = name
			}
			if !strings.EqualFold(out[i].Value, v) && countFold(text, v) > countFold(text, out[i].Value) {
				out[i].Value = v
			}
			return
		}
		seen[k] = len(out)
		out = append(out, Identifier{name, v})
	}
	for _, f := range identifierForms {
		for _, m := range f.re.FindAllStringSubmatch(text, -1) {
			v := m[f.group]
			switch f.name {
			case "cloud_id":
				// The serial alone, so it hashes as ipctool's cloudId does.
				if xm := xmSerial.FindString(v); xm != "" {
					v = xm
				}
			case "hik_serial":
				v = strings.ReplaceAll(v, "\x00", "")
			}
			add(f.name, v)
		}
	}
	return out
}

// identifierForm is one way a text names the camera's identity: the
// identifier's name, the expression, and the group of it that is the value.
type identifierForm struct {
	name  string
	re    *regexp.Regexp
	group int
}

// identifierForms are the forms textIdentifiers reads, in its order; the
// backup check (ScanBackup) looks for the same in a flash dump.
var identifierForms = func() []identifierForm {
	fs := []identifierForm{{"cloud_id", cloudKeys, 2}}
	for _, re := range deviceForms {
		fs = append(fs, identifierForm{"device_id", re, 1})
	}
	for _, re := range secretKeys {
		fs = append(fs, identifierForm{"cloud_secret", re, 1})
	}
	return append(fs, identifierForm{"cloud_ap", apName, 1},
		identifierForm{"hik_serial", hikSerial, 1}, identifierForm{"hik_serial", hikShort, 1})
}()

// plausibleIdentifier: v, read as name, is a value and not a word -- a
// cloud ID, a serial or a device ID has a digit in it -- nor a run of
// zeros or Fs.
func plausibleIdentifier(name, v string) bool {
	if (name == "cloud_id" || name == "hik_serial" || name == "device_id") && !strings.ContainsAny(v, "0123456789") {
		return false
	}
	return alnum.MatchString(v) && !zeroish(v)
}

// alnum: a value with a letter or a digit in it. One a sender masked by hand
// ("CloudCryNum" : "#######") is no identifier, and replacing it would take
// every run of #s in the log with it (r-7tb674nu).
var alnum = regexp.MustCompile(`[A-Za-z0-9]`)

func countFold(text, v string) int {
	return strings.Count(strings.ToLower(text), strings.ToLower(v))
}

// sameIdentifier: one value, or one Xiongmai serial's two spellings --
// ipctool's cloudId is often the sixteen digits alone.
func sameIdentifier(a, b string) bool {
	if strings.EqualFold(a, b) {
		return true
	}
	ha, hb := xmHead(a), xmHead(b)
	return ha != "" && strings.EqualFold(ha, hb)
}

// xmHead is a Xiongmai serial's sixteen hex digits: of the whole serial, or
// of the digits alone as ipctool's cloudId has them. "" for anything else.
func xmHead(v string) string {
	if m := xmSerial.FindStringSubmatch(v); m != nil {
		return m[1]
	}
	if xmDigits.MatchString(v) {
		return v
	}
	return ""
}

var xmDigits = regexp.MustCompile(`(?i)^[0-9a-f]{16}$`)
