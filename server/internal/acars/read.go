package acars

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func itoa(n int) string { return strconv.Itoa(n) }
func atoi(s string) int { n, _ := strconv.Atoi(strings.TrimSpace(s)); return n }
func atof(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v
}

func thousands(n int) string {
	if n < 0 {
		return "−" + thousands(-n)
	}
	s := itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func degrees(c float64) string {
	s := strconv.FormatFloat(math.Abs(math.Round(c*10)/10), 'f', -1, 64)
	if c < 0 && s != "0" {
		s = "−" + s
	}
	return s + " °C"
}

func feet(n int) string { return thousands(n) + " ft" }

// clock reads HHMM or HHMMSS and writes 12:18 UTC.
func clock(s string) (string, bool) {
	if (len(s) != 4 && len(s) != 6) || strings.Trim(s, "0123456789") != "" || atoi(s[:2]) > 23 || atoi(s[2:4]) > 59 || (len(s) == 6 && atoi(s[4:]) > 59) {
		return "", false
	}
	return s[:2] + ":" + s[2:4] + " UTC", true
}

// fits says whether a time of day in a message is close to when the message was heard.
func fits(hhmm string, at time.Time, within time.Duration) bool {
	if _, ok := clock(hhmm); !ok {
		return false
	}
	d := time.Duration(atoi(hhmm[:2])*60+atoi(hhmm[2:4]))*time.Minute - time.Duration(at.UTC().Hour()*60+at.UTC().Minute())*time.Minute
	d = (d + 36*time.Hour) % (24 * time.Hour) // noon means "the same time"
	return (d - 12*time.Hour).Abs() <= within
}

func wind(dir, kt int) string {
	if kt == 0 {
		return "calm"
	}
	return "from the " + compass(float64(dir)) + " (" + itoa(dir) + "°) at " + itoa(kt) + " kt"
}

func (m *Message) fact(name, value string) {
	if value != "" {
		m.Facts = append(m.Facts, Fact{name, value})
	}
}

func (m *Message) at(lat, lon float64) bool {
	if math.Abs(lat) > 90 || math.Abs(lon) > 180 || (lat == 0 && lon == 0) {
		return false
	}
	m.Lat, m.Lon = &lat, &lon
	return true
}

func (m *Message) where() string {
	if m.Lat == nil || m.Lon == nil {
		return ""
	}
	return near(*m.Lat, *m.Lon)
}

func (m *Message) route(from, to string) {
	if from != "" {
		m.From = from
	}
	if to != "" {
		m.To = to
	}
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func sentence(parts ...string) string {
	var p []string
	for _, s := range parts {
		if s != "" {
			p = append(p, s)
		}
	}
	if len(p) == 0 {
		return ""
	}
	return capital(strings.Join(p, ", ")) + "."
}

// read finds out which format a message has. The first reader that is sure wins.
func read(m *Message, raw, decoded string, meta map[string]string) {
	m.Title = labelTitle(m.Label)
	t := strings.TrimSpace(raw)
	switch {
	case isAck(m.Label):
		m.Kind = "link"
	case readDecoded(m, decoded):
	case t == "" && linkLabels[m.Label]:
		m.Kind = "link"
		if m.Label == "5V" {
			m.Text = "The aircraft changes to another radio link."
		}
	case readTimes(m, meta):
	case t == "":
		m.Kind = "other"
		m.Text = "This message has no text."
	case readLink(m, t):
	case readFaults(m, raw):
	case readWeather(m, raw):
	case readFlightReport(m, t):
	case readATIS(m, t):
	case readWeatherRequest(m, t):
	case readPosition(m, t):
	case readMETAR(m, t):
	case coded(t):
		m.Kind = "coded"
		m.Title = "Coded airline data"
		m.Text = "Packed or encrypted for the airline. It cannot be read without the airline's own software."
	case words(t):
		m.Kind = "text"
		if labels[m.Label] == "" || m.Label == "H1" || m.Label == "5Z" || m.Label == "10" {
			m.Title = "Text message"
		}
		m.Text = strings.Join(strings.Fields(t), " ")
	default:
		m.Kind = "other"
		readLoose(m, t)
	}
}

/* ---------- radio link ---------- */

var linkRe = regexp.MustCompile(`^\d([EL])([VSHG2CXI])(\d{6})([VSHG2CXI]*)(?:/(.*))?$`)
var linkNames = map[rune]string{'V': "VHF radio", 'S': "satellite", 'H': "shortwave radio", 'G': "Globalstar satellite", 'C': "ICO satellite", '2': "digital VHF radio (VDL 2)", 'X': "Inmarsat satellite", 'I': "Iridium satellite"}

func readLink(m *Message, t string) bool {
	x := linkRe.FindStringSubmatch(t)
	if m.Label != "SA" || x == nil {
		return false
	}
	at, ok := clock(x[3])
	if !ok {
		return false
	}
	m.Kind = "link"
	verb := " lost at "
	if x[1] == "E" {
		verb = " set up at "
	}
	var can []string
	for _, c := range x[4] {
		can = append(can, linkNames[c])
	}
	m.Text = "Link by " + linkNames[rune(x[2][0])] + verb + at + "."
	if len(can) > 0 {
		m.Text += " Available: " + strings.Join(can, ", ") + "."
	}
	return true
}

/* ---------- times at the gate and on the runway ---------- */

func readTimes(m *Message, meta map[string]string) bool {
	var p []string
	for _, k := range [][2]string{{"gate_out", "left the gate at "}, {"wheels_off", "took off at "}, {"wheels_on", "landed at "}, {"gate_in", "reached the gate at "}, {"eta", "expected to land at "}} {
		if c, ok := clock(meta[k[0]]); ok {
			p = append(p, k[1]+c)
		}
	}
	if len(p) == 0 {
		return false
	}
	m.Kind = "times"
	m.Text = sentence(p...)
	return true
}

/* ---------- faults: Boeing's Present Leg Faults ---------- */

type fault struct {
	name, detail, at string
	seen             []occurrence
}
type occurrence struct{ from, to int } // minutes since 1970, to is -1 while it lasts
type faults struct {
	page     int // number of the last page
	got      int // pages received
	written  string
	from, to string
	model    string
	list     []fault
	lost     string
}

var (
	plfRe  = regexp.MustCompile(`^PLF (\d+) \d\d[A-Z]{3}\d\d (\d{4}) (?:[A-Z0-9]{2} )?(\S+) (\S+) ([A-Z0-9]{4})/([A-Z0-9]{4})\b`)
	itemRe = regexp.MustCompile(`(FDE|MSG) (\d{5,10}) [A-Z] (\d{4}) \d\d[A-Z]{3}\d\d|DB (\S[^\n]*?)(?:\n|  |$)|OC\s*(\d{4}) (\d\d[A-Z]{3}\d\d)\s*:\s*(?:(\d{4}) (\d\d[A-Z]{3}\d\d)|- -)`)
	occRe  = regexp.MustCompile(`OC\s*\d{4} \d\d[A-Z]{3}\d\d\s*:`)
)

func minute(hhmm, date string) int {
	t, err := time.Parse("150402Jan06", hhmm+date[:2]+date[2:3]+strings.ToLower(date[3:5])+date[5:])
	if err != nil {
		return -1
	}
	return int(t.Unix() / 60)
}

func readFaults(m *Message, raw string) bool {
	t := strings.TrimSpace(raw)
	h := plfRe.FindStringSubmatch(t)
	if h == nil && (m.Label != "H1" || len(occRe.FindAllString(t, 3)) < 3) {
		return false
	}
	f := &faults{got: 1}
	if h != nil {
		f.page = atoi(h[1])
		f.written, _ = clock(h[2])
		f.from, f.to = h[5], h[6]
		if strings.Contains(t, " BCG38-0MFC-") {
			f.model = "Boeing 737 MAX"
		}
	}
	for _, x := range itemRe.FindAllStringSubmatch(t, -1) {
		switch {
		case x[1] != "":
			n := fault{name: "Maintenance message " + x[2]}
			if x[1] == "FDE" {
				n.name = "Shown to the pilots, code " + x[2]
			}
			if c := chapters[x[2][:2]]; c != "" {
				n.name = c + ". " + n.name
			}
			n.at, _ = clock(x[3])
			f.list = append(f.list, n)
		case x[4] != "":
			if n := len(f.list); n > 0 && f.list[n-1].name != "" {
				f.list[n-1].detail = strings.TrimSpace(x[4])
			}
		default:
			if len(f.list) == 0 {
				f.list = append(f.list, fault{})
			}
			o := occurrence{minute(x[5], x[6]), -1}
			if x[7] != "" {
				o.to = minute(x[7], x[8])
			}
			if o.from > 0 {
				l := &f.list[len(f.list)-1]
				l.seen = append(l.seen, o)
			}
		}
	}
	m.Kind, m.Title, m.fault = "fault", "Fault report from the maintenance computer", f
	return true
}

// merge adds the next page. Times at its start belong to the last fault of the page before.
func (f *faults) merge(n *faults) {
	if n.page > 0 {
		f.page, f.written = n.page, n.written
	}
	if n.from != "" {
		f.from, f.to = n.from, n.to
	}
	if n.model != "" {
		f.model = n.model
	}
	if len(f.list) > 0 && len(n.list) > 0 && n.list[0].name == "" {
		l := &f.list[len(f.list)-1]
		l.seen = append(l.seen, n.list[0].seen...)
		n.list = n.list[1:]
	}
	f.list = append(f.list, n.list...)
	f.got += n.got
	f.lost = join2(f.lost, n.lost)
}

func (o occurrence) String() string { return time.Unix(int64(o.from)*60, 0).UTC().Format("15:04") }

func times(seen []occurrence) string {
	if len(seen) == 0 {
		return ""
	}
	first, last, longest, open := seen[0], seen[0], 0, false
	for _, o := range seen {
		if o.from < first.from {
			first = o
		}
		if o.from > last.from {
			last = o
		}
		if o.to < 0 {
			open = true
		} else {
			longest = max(longest, o.to-o.from)
		}
	}
	s := "seen once, at " + first.String() + " UTC"
	if len(seen) > 1 {
		s = "seen " + itoa(len(seen)) + " times between " + first.String() + " and " + last.String() + " UTC"
		if longest <= 1 {
			s += ", each time for a minute or less"
		} else {
			s += ", for up to " + itoa(longest) + " minutes"
		}
	}
	if open {
		s += ", still there when the report was sent"
	}
	return s
}

func (f *faults) explain(m *Message) {
	gone := f.lost
	if n := f.page - f.got; n == 1 {
		gone = join2(gone, "One earlier page was not received.")
	} else if n > 1 {
		gone = join2(gone, itoa(n)+" earlier pages were not received.")
	}
	if !strings.HasSuffix(m.Raw, "EOR") && !strings.Contains(gone, noEnd) {
		gone = join2(gone, noEnd)
	}
	m.route(f.from, f.to)
	m.Facts = nil
	m.fact("Aircraft type", f.model)
	m.fact("Report written", f.written)
	named, unnamed := 0, []occurrence(nil)
	for _, x := range f.list {
		if x.name == "" {
			unnamed = append(unnamed, x.seen...)
			continue
		}
		named++
		v := x.name
		if x.detail != "" {
			v += ", " + x.detail
		}
		if s := times(x.seen); s != "" {
			v += ", " + s
		} else if x.at != "" {
			v += ", at " + x.at
		}
		m.fact("Fault "+itoa(named), v)
	}
	switch {
	case named == 1:
		m.Text = "The aircraft reports one fault from this flight."
	case named > 1:
		m.Text = "The aircraft reports " + itoa(named) + " faults from this flight."
	case len(unnamed) > 0:
		m.Text = "A fault was " + times(unnamed) + ". Which one it is stands in a part that was not received."
	default:
		m.Text = "No faults on this flight."
		if gone != "" {
			m.Text = "The received parts name no fault."
		}
	}
	m.Note = join2(gone, "Such reports go to the airline's mechanics after or during most flights and do not mean danger.")
}

/* ---------- weather measured by the aircraft ---------- */

var (
	absHead  = regexp.MustCompile(`^(?:ABS|SB0|EB0)\d{3}[A-Z]{2}_(.{8})([A-Z]{4})([A-Z]{4})`)
	absPoint = regexp.MustCompile(`([ \d-]{6})([ \d-]{7})(\d{4})([ \d-]{6})([ +-]\d\d[\d-])(\d{3})(\d{3})`)
	csvPoint = regexp.MustCompile(`([NS])(\d\d)(\d\d\.\d),([EW])(\d{3})(\d\d\.\d),\d\d(\d{4}),\s?(-?\d+),\s?([-+]?\d+\.\d),(\d{3}),(\d{3}),`)
	h2Head   = regexp.MustCompile(`^02E\d\d([A-Z]{4})([A-Z]{4})`)
	h2Point  = regexp.MustCompile(`([NS])(\d\d)(\d{3})([EW])(\d{3})(\d{3})(\d{4})(\d{3})\d([MP])(\d{3})(\d{3})(\d{3})G`)
)

type observation struct {
	lat, lon, temp float64
	at             string
	alt, dir, kt   int
}

func readWeather(m *Message, raw string) bool {
	t := strings.TrimLeft(raw, " \n")
	var obs []observation
	add := func(o observation) {
		if c, ok := clock(o.at); ok && math.Abs(o.lat) <= 90 && math.Abs(o.lon) <= 180 && o.dir <= 360 && o.temp > -95 && o.temp < 60 && o.alt > -1500 && o.alt < 60000 {
			o.at = c
			obs = append(obs, o)
		}
	}
	sign := func(s string, v float64) float64 {
		if s == "S" || s == "W" || s == "M" {
			return -v
		}
		return v
	}
	if h := absHead.FindStringSubmatch(t); h != nil {
		m.route(h[2], h[3])
		for _, line := range strings.Split(t[len(h[0]):], "\n") {
			for _, x := range absPoint.FindAllStringSubmatch(line, -1) {
				c := atof(strings.Trim(x[5][1:3], " "))
				if d := x[5][3]; d != '-' {
					c += float64(d-'0') / 10
				}
				if x[5][0] == '-' {
					c = -c
				}
				add(observation{atof(x[1]) / 1000, atof(x[2]) / 1000, c, x[3], atoi(x[4]), atoi(x[6]), atoi(x[7])})
			}
		}
	} else if h := h2Head.FindStringSubmatch(t); h != nil {
		m.route(h[1], h[2])
		for _, x := range h2Point.FindAllStringSubmatch(t, -1) {
			add(observation{sign(x[1], atof(x[2])+atof(x[3])/600), sign(x[4], atof(x[5])+atof(x[6])/600), sign(x[9], atof(x[10])/10), x[7], atoi(x[8]) * 100, atoi(x[11]), atoi(x[12])})
		}
	}
	if len(obs) == 0 && m.Label == "H1" {
		for _, x := range csvPoint.FindAllStringSubmatch(t, -1) {
			add(observation{sign(x[1], atof(x[2])+atof(x[3])/60), sign(x[4], atof(x[5])+atof(x[6])/60), atof(x[9]), x[7], atoi(x[8]), atoi(x[10]), atoi(x[11])})
		}
	}
	if len(obs) == 0 {
		return false
	}
	o := obs[len(obs)-1]
	m.Kind, m.Title = "weather", "Weather measured by the aircraft"
	m.at(o.lat, o.lon)
	m.Text = sentence(strings.TrimSpace(m.where()+" at "+o.at), "flying at "+feet(o.alt)) + " Outside " + degrees(o.temp) + ", wind " + wind(o.dir, o.kt) + "."
	if len(obs) > 1 {
		m.fact("Measurements", itoa(len(obs))+", from "+strings.TrimSuffix(obs[0].at, " UTC")+" to "+o.at)
	}
	return true
}

/* ---------- requests ---------- */

var (
	atisRe = regexp.MustCompile(`^/?[A-Z0-9]{4,7}\.TI2/\d{3}([A-Z]{4})([ADE])[0-9A-F]{4}`)
	staRe  = regexp.MustCompile(`/STA ([A-Z]{4})`)
	icaoRe = regexp.MustCompile(`\b[A-Z]{4}\b`)
	pairRe = regexp.MustCompile(`\b([A-Z]{4})[/ ,-]?([A-Z]{4})\b`)
)

func readATIS(m *Message, t string) bool {
	x := atisRe.FindStringSubmatch(t)
	if x == nil {
		return false
	}
	m.Kind, m.Title = "request", "Request for airport information (ATIS)"
	what := map[string]string{"A": "arrival information", "D": "departure information", "E": "en-route information"}[x[2]]
	m.Text = "The crew asks for the " + what + " of " + place(x[1]) + ": weather, runways in use and notices."
	return true
}

func readWeatherRequest(m *Message, t string) bool {
	var codes []string
	if strings.Contains(t, "WXRQ") {
		for _, x := range staRe.FindAllStringSubmatch(t, -1) {
			codes = append(codes, x[1])
		}
		if x := pairRe.FindStringSubmatch(t[strings.Index(t, "WXRQ")+4:]); x != nil && known(x[1]) && known(x[2]) {
			m.route(x[1], x[2])
		}
	} else if m.Label == "5U" {
		for _, c := range icaoRe.FindAllString(t, -1) {
			if known(c) {
				codes = append(codes, c)
			}
		}
	}
	if len(codes) == 0 {
		return false
	}
	for i, c := range codes {
		codes[i] = place(c)
	}
	m.Kind, m.Title = "request", "Weather request"
	m.Text = "The crew asks for the weather at " + list(codes) + "."
	return true
}

func list(s []string) string {
	if len(s) < 2 {
		return strings.Join(s, "")
	}
	return strings.Join(s[:len(s)-1], ", ") + " and " + s[len(s)-1]
}

/* ---------- positions ---------- */

var (
	todRe   = regexp.MustCompile(`^(?:[A-Z0-9]{2,8}/\d\d[A-Z]{3}\d\d )?(\d\d):?(\d\d):?(\d\d),(\d{1,5}),(\d{4})?\s*,\s*(\d{1,6})?\s*,\s*[NS]`)
	slashRe = regexp.MustCompile(`^/\d{6}/(\d{4})/[A-Z0-9]{2,8}/(\d{1,5})/\s*[NS]`)
	posRe   = regexp.MustCompile(`POS([NS])(\d\d)(\d{3})([EW])(\d{3})(\d{3}),([A-Z0-9-]*),(\d{6})?,(\d{2,3})?(?:,([A-Z0-9-]*),(\d{6})?(?:,([A-Z0-9-]*),([MP]\d{1,2})?(?:,(\d{3})(\d{2,3}))?)?)?`)
	fpnRe   = regexp.MustCompile(`:DA:([A-Z]{4})[^\n]*?:AA:([A-Z]{4})`)
	viaRe   = regexp.MustCompile(`:F:([^:\n]+)`)
	flRe    = regexp.MustCompile(`\bFL ?(\d{3})\b`)
	etaRe   = regexp.MustCompile(`\bETA[ :/]*(\d{4})\b`)
	minRe   = regexp.MustCompile(`([NS])\s?(\d{2})(\d{2})[.]?(\d)[ ,/]?([EW])\s?(\d{3})(\d{2})[.]?(\d)(?:\D|$)`) // N51282W000270, N5128.2W00027.0
	decRe   = regexp.MustCompile(`([NS])\s*(\d{1,2}\.\d{2,4})[ ,/]{0,2}([EW])\s*(\d{1,3}\.\d{2,4})(?:\D|$)`)     // N51.4703,W000.4512, N 51.470 W  0.451
)

// Position finds a position in a text. Several house styles are in use. Each one here is strict
// enough not to mistake other numbers for a place.
func Position(t string) (lat, lon float64, ok bool) {
	if x := minRe.FindStringSubmatch(t); x != nil {
		mi, mo := atof(x[3]+"."+x[4]), atof(x[7]+"."+x[8])
		if mi < 60 && mo < 60 {
			lat, lon, ok = atof(x[2])+mi/60, atof(x[6])+mo/60, true
			if x[1] == "S" {
				lat = -lat
			}
			if x[5] == "W" {
				lon = -lon
			}
		}
	} else if x := decRe.FindStringSubmatch(t); x != nil {
		lat, lon, ok = atof(x[2]), atof(x[4]), true
		if x[1] == "S" {
			lat = -lat
		}
		if x[3] == "W" {
			lon = -lon
		}
	}
	if !ok || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return 0, 0, false
	}
	return lat, lon, true
}

func readPosition(m *Message, t string) bool {
	lat, lon, ok := Position(t)
	if !ok || !m.at(lat, lon) {
		return false
	}
	at, alt, eta := "", -1, ""
	if x := todRe.FindStringSubmatch(t); x != nil {
		at, _ = clock(x[1] + x[2])
		alt = atoi(x[4])
		eta, _ = clock(x[5])
		if x[6] != "" && atoi(x[6]) > 0 && atoi(x[6]) < 3000 {
			m.fact("Fuel on board", "about "+thousands(atoi(x[6])*100)+" kg or lb, the unit is not sent")
		}
	} else if x := slashRe.FindStringSubmatch(t); x != nil && fits(x[1], m.Time, 30*time.Minute) {
		at, _ = clock(x[1])
		alt = atoi(x[2])
	}
	if x := flRe.FindStringSubmatch(t); alt < 0 && x != nil {
		alt = atoi(x[1]) * 100
	}
	if x := etaRe.FindStringSubmatch(t); eta == "" && x != nil {
		eta, _ = clock(x[1])
	}
	m.Kind, m.Title = "position", "Position report"
	m.position(at, alt, eta)
	return true
}

func (m *Message) position(at string, alt int, eta string) {
	if alt > 60000 {
		alt = -1
	}
	high := ""
	if alt >= 0 {
		high = "flying at " + feet(alt)
		if alt < 100 {
			high = "on or near the ground"
		}
	}
	w := m.where()
	if at != "" {
		w = strings.TrimSpace(w + " at " + at)
	}
	m.Text = sentence(w, high)
	if eta != "" {
		m.Text = strings.TrimSpace(m.Text + " Expected to land at " + eta + ".")
	}
	if m.Text == "" {
		m.Text = "The aircraft reports where it is."
	}
}

// readFlightReport reads what the flight computer sends (ARINC 702A): positions and flight plans.
func readFlightReport(m *Message, t string) bool {
	if x := posRe.FindStringSubmatch(t); x != nil {
		lat, lon := atof(x[2])+atof(x[3])/600, atof(x[5])+atof(x[6])/600
		if x[1] == "S" {
			lat = -lat
		}
		if x[4] == "W" {
			lon = -lon
		}
		if atof(x[3]) >= 600 || atof(x[6]) >= 600 || !m.at(lat, lon) {
			return false
		}
		m.Kind, m.Title = "position", "Position report from the flight computer"
		at, _ := clock(x[8])
		alt := -1
		if x[9] != "" {
			alt = atoi(x[9]) * 100
		}
		m.position(at, alt, "")
		m.fact("Last waypoint", x[7])
		if next, ok := clock(x[11]); ok && x[10] != "" {
			m.fact("Next waypoint", x[10]+", at "+next)
		} else {
			m.fact("Next waypoint", x[10])
		}
		if x[13] != "" {
			m.fact("Temperature", degrees(atof(strings.NewReplacer("M", "-", "P", "").Replace(x[13]))))
		}
		if x[14] != "" && atoi(x[14]) <= 360 {
			m.fact("Wind", wind(atoi(x[14]), atoi(x[15])))
		}
		return true
	}
	if x := fpnRe.FindStringSubmatch(t); x != nil {
		m.Kind, m.Title = "other", "Flight plan"
		m.route(x[1], x[2])
		m.Text = "The planned route from " + place(x[1]) + " to " + place(x[2]) + "."
		if v := viaRe.FindStringSubmatch(t); v != nil {
			m.fact("Route", strings.Join(strings.FieldsFunc(v[1], func(r rune) bool { return r == '.' }), " "))
		}
		return true
	}
	return false
}

/* ---------- airport weather (METAR) ---------- */

var (
	metarRe = regexp.MustCompile(`\b(?:METAR|SPECI)\s+(?:COR\s+)?([A-Z]{4})\s+\d\d(\d{4})Z\s+([^=\n]*(?:\n[^=\n]+)*)`)
	mWind   = regexp.MustCompile(`\b(\d{3}|VRB)(\d{2,3})(?:G(\d{2,3}))?(KT|MPS)\b`)
	mVis    = regexp.MustCompile(`(?:KT|MPS)(?:\s+\d{3}V\d{3})?\s+(\d{4})\b`)
	mSM     = regexp.MustCompile(`\b(\d{1,2})SM\b`)
	mCloud  = regexp.MustCompile(`\b(FEW|SCT|BKN|OVC)(\d{3})(CB|TCU)?`)
	mTemp   = regexp.MustCompile(`\s(M?\d\d)/(M?\d\d)\b`)
	mQNH    = regexp.MustCompile(`\bQ(\d{4})\b`)
	mAlt    = regexp.MustCompile(`\bA(\d{4})\b`)
)

func readMETAR(m *Message, t string) bool {
	x := metarRe.FindStringSubmatch(t)
	if x == nil {
		return false
	}
	at, ok := clock(x[2])
	if !ok {
		return false
	}
	b, p := " "+x[3], []string{}
	if w := mWind.FindStringSubmatch(b); w != nil {
		unit := map[string]string{"KT": " kt", "MPS": " m/s"}[w[4]]
		s := "wind " + strings.TrimSuffix(wind(atoi(w[1]), max(atoi(w[2]), 1)), " kt") + unit
		if w[1] == "VRB" {
			s = "variable wind of " + itoa(atoi(w[2])) + unit
		} else if atoi(w[2]) == 0 {
			s = "no wind"
		} else {
			s = "wind from the " + compass(atof(w[1])) + " (" + itoa(atoi(w[1])) + "°) at " + itoa(atoi(w[2])) + unit
		}
		if w[3] != "" {
			s += ", gusts of " + itoa(atoi(w[3])) + unit
		}
		p = append(p, s)
	}
	if v := mVis.FindStringSubmatch(b); v != nil {
		if v[1] == "9999" {
			p = append(p, "visibility 10 km or more")
		} else {
			p = append(p, "visibility "+thousands(atoi(v[1]))+" m")
		}
	} else if v := mSM.FindStringSubmatch(b); v != nil {
		p = append(p, "visibility "+v[1]+" miles")
	} else if strings.Contains(b, "CAVOK") {
		p = append(p, "clear view and no low clouds")
	}
	for _, c := range mCloud.FindAllStringSubmatch(b, 3) {
		s := map[string]string{"FEW": "a few clouds", "SCT": "scattered clouds", "BKN": "broken clouds", "OVC": "closed clouds"}[c[1]] + " at " + feet(atoi(c[2])*100)
		if c[3] == "CB" {
			s += " with thunderclouds"
		}
		p = append(p, s)
	}
	if v := mTemp.FindStringSubmatch(b); v != nil {
		p = append(p, degrees(atof(strings.Replace(v[1], "M", "-", 1))), "dew point "+degrees(atof(strings.Replace(v[2], "M", "-", 1))))
	}
	if v := mQNH.FindStringSubmatch(b); v != nil {
		p = append(p, "pressure "+itoa(atoi(v[1]))+" hPa")
	} else if v := mAlt.FindStringSubmatch(b); v != nil {
		p = append(p, "pressure "+itoa(int(math.Round(atof(v[1])/100*33.8639)))+" hPa")
	}
	if len(p) == 0 {
		return false
	}
	m.Kind, m.Title = "weather", "Airport weather"
	m.Text = place(x[1]) + " at " + at + ": " + strings.Join(p, ", ") + "."
	return true
}

/* ---------- everything else ---------- */

// coded recognises packed data: a long run without a space and full of signs.
func coded(t string) bool {
	longest := 0
	for _, f := range strings.Fields(t) {
		longest = max(longest, len(f))
	}
	signs := 0
	for _, r := range t {
		if strings.ContainsRune("+():,-*;?!&'\"=<>@#%", r) {
			signs++
		}
	}
	return longest >= 60 && signs*10 >= len(t)
}

var wordRe = regexp.MustCompile(`\b[A-Za-z]{3,}\b`)

// words recognises a text that people wrote for people.
func words(t string) bool {
	n, letters, digits := 0, 0, 0
	for _, w := range wordRe.FindAllString(t, -1) {
		if !known(w) && strings.ContainsAny(strings.ToUpper(w), "AEIOUY") {
			n++
		}
	}
	for _, r := range t {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z':
			letters++
		}
	}
	return (n >= 3 && letters > 2*digits || n == 2 && letters > 4*digits) && letters*2 > len(t) || n >= 1 && digits == 0 && strings.Trim(strings.ToUpper(t), "ABCDEFGHIJKLMNOPQRSTUVWXYZ .,'?!") == "" && len(t) > 5
}

func readLoose(m *Message, t string) {
	if x := pairRe.FindStringSubmatch(t); x != nil && known(x[1]) && known(x[2]) && x[1] != x[2] {
		m.route(x[1], x[2])
	}
	m.Text = "This airline or maker uses its own format, which is not public."
}
