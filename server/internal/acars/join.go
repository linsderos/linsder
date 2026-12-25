// Package acars turns the short coded messages between airliners and the ground into plain words.
//
// The formats are those of the ARINC 618, 620, 622 and 702A standards and of a few airlines and
// makers. Where a format is not public, the meaning follows the open notes and decoder of the
// Airframes project (see THIRD_PARTY.md). What is not known is shown as received, never guessed.
package acars

import (
	"sort"
	"strings"
	"time"

	"github.com/linsderos/linsder/server/internal/store"
)

// Fact is one named value in a message.
type Fact struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Message is one whole message, put together from all its parts.
type Message struct {
	ID      string    `json:"id"`
	Time    time.Time `json:"time"`
	Flight  string    `json:"flight,omitempty"`
	Airline string    `json:"airline,omitempty"`
	Tail    string    `json:"tail,omitempty"`
	Label   string    `json:"label"`
	Kind    string    `json:"kind"` // fault, weather, position, request, times, control, text, coded, other, link
	Title   string    `json:"title"`
	Text    string    `json:"text,omitempty"`
	Facts   []Fact    `json:"facts,omitempty"`
	Note    string    `json:"note,omitempty"`
	From    string    `json:"from,omitempty"`
	To      string    `json:"to,omitempty"`
	Route   string    `json:"route,omitempty"`
	Lat     *float64  `json:"lat,omitempty"`
	Lon     *float64  `json:"lon,omitempty"`
	FreqMHz float64   `json:"freq_mhz,omitempty"`
	SNR     *float64  `json:"snr,omitempty"`
	Parts   int       `json:"parts,omitempty"`   // received parts, when there is more than one
	Repeats int       `json:"repeats,omitempty"` // how often it was sent, when more than once
	Errors  string    `json:"errors,omitempty"`
	Raw     string    `json:"raw,omitempty"`

	fault *faults
	last  time.Time
	num   string
}

const (
	sameMessage = 10 * time.Minute // parts and repeats of one message arrive within this time
	noText      = "(label "        // what the station stores for a message without text
	gap         = "\n…\n"          // stands for parts that were not received
)

type group struct {
	key    string
	events []store.SignalEvent
	parts  map[int]string // by letter, A = 0
	whole  string         // the decoder's own assembly of parts A to upTo
	upTo   int
	sent   map[int]int
	more   map[int]bool
	ended  bool
}

// split takes "M04A" apart: number M04, part A. Messages from the ground have no number.
func split(number string) (string, int, bool) {
	if len(number) != 4 || number[3] < 'A' || number[3] > 'Z' {
		return "", 0, false
	}
	return number[:3], int(number[3] - 'A'), true
}

func text(ev store.SignalEvent) string {
	if strings.HasPrefix(ev.Message, noText) && strings.HasSuffix(ev.Message, "no text)") {
		return ""
	}
	return ev.Message
}

func (g *group) add(ev store.SignalEvent, part int) {
	t := text(ev)
	g.events = append(g.events, ev)
	g.sent[part]++
	if ev.Meta["more"] != "" {
		g.more[part] = true
	}
	first, have := g.parts[0]
	if part > 0 && (ev.Meta["whole"] != "" || have && len(t) > len(first) && strings.HasPrefix(t, strings.TrimSpace(first))) {
		g.whole, g.upTo = t, part // the decoder had all parts and printed the complete text
		return
	}
	if len(t) >= len(g.parts[part]) {
		g.parts[part] = t
	}
}

// join returns the text with gaps marked, how many parts it has, and which are missing before it.
func (g *group) join() (string, int, []int) {
	var b strings.Builder
	next, n := 0, 0
	var missing []int
	if g.whole != "" {
		b.WriteString(g.whole)
		next, n = g.upTo+1, g.upTo+1
	}
	var order []int
	for p := range g.parts {
		if p >= next {
			order = append(order, p)
		}
	}
	sort.Ints(order)
	for _, p := range order {
		if p > next {
			for ; next < p; next++ {
				missing = append(missing, next)
			}
			b.WriteString(gap)
		}
		b.WriteString(g.parts[p])
		next = p + 1
		n++
	}
	g.ended = !g.more[next-1]
	return b.String(), n, missing
}

// Read puts received messages together and explains them, newest first. Events may come in any order.
func Read(events []store.SignalEvent) []Message {
	evs := append([]store.SignalEvent(nil), events...)
	sort.SliceStable(evs, func(i, j int) bool { return evs[i].Timestamp.Before(evs[j].Timestamp) })
	open := map[string]*group{}
	var groups []*group
	for _, ev := range evs {
		if ev.Mode != "acars" {
			continue
		}
		num, part, numbered := split(ev.Meta["number"])
		key := ev.Tail + "|" + ev.Flight + "|" + ev.Label + "|" + num
		if !numbered {
			key += ev.Message
		}
		g := open[key]
		if g == nil || ev.Timestamp.Sub(g.events[len(g.events)-1].Timestamp) > sameMessage {
			g = &group{key: num, parts: map[int]string{}, sent: map[int]int{}, more: map[int]bool{}}
			open[key] = g
			groups = append(groups, g)
		}
		g.add(ev, part)
	}
	out := make([]Message, 0, len(groups))
	for _, g := range groups {
		m := g.message()
		if m.fault != nil {
			if p := pageBefore(out, m); p != nil { // the next page of the same report
				p.fault.merge(m.fault)
				p.Raw += "\n\n" + m.Raw
				p.Parts = max(p.Parts, 1) + max(m.Parts, 1)
				p.last, p.num, p.ID, p.Time = m.last, m.num, m.ID, m.Time
				p.fault.explain(p)
				continue
			}
			m.fault.explain(&m)
		}
		out = append(out, m)
	}
	for i := range out {
		if m := &out[i]; m.From != "" && m.To != "" {
			m.Route = place(m.From) + " to " + place(m.To)
		} else if m.From != "" {
			m.Route = "from " + place(m.From)
		} else if m.To != "" {
			m.Route = "to " + place(m.To)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out
}

func pageBefore(out []Message, m Message) *Message {
	for i := len(out) - 1; i >= 0; i-- {
		p := &out[i]
		if p.fault != nil && p.Tail == m.Tail && p.Flight == m.Flight && p.num != m.num {
			if d := m.last.Sub(p.last); d >= 0 && d <= sameMessage && m.fault.page != 1 {
				return p
			}
			return nil
		}
	}
	return nil
}

// Plain is the short form for one received part, for lists that show every signal.
func Plain(ev store.SignalEvent) string {
	r := Read([]store.SignalEvent{ev})
	if len(r) == 0 {
		return ""
	}
	m := r[0]
	_, part, _ := split(ev.Meta["number"])
	piece := ev.Meta["whole"] == "" && (part > 0 || ev.Meta["more"] != "")
	switch {
	case m.Raw == "" && m.Kind != "times", m.Kind == "coded":
		return m.Title
	case piece && (m.Kind == "fault" || m.Kind == "other"):
		return m.Title + ", part " + itoa(part+1) + " of a long message"
	case m.Kind == "other" && m.From == "":
		return m.Title + ": " + strings.Join(strings.Fields(m.Raw), " ")
	case m.Kind == "text":
		return m.Text
	}
	return m.Title + ". " + m.Text
}

func (g *group) message() Message {
	last := g.events[len(g.events)-1]
	m := Message{ID: last.ID, Time: last.Timestamp, last: last.Timestamp, num: g.key, Flight: last.Flight, Airline: airline(last.Flight), Tail: last.Tail, Label: last.Label,
		FreqMHz: last.FreqMHz, SNR: last.SNR, Lat: last.Lat, Lon: last.Lon, From: last.Meta["from"], To: last.Meta["to"], Errors: last.Meta["errors"]}
	raw, parts, missing := g.join()
	m.Raw = strings.TrimSpace(raw)
	if parts > 1 || len(missing) > 0 {
		m.Parts = parts
	}
	for _, n := range g.sent {
		if n > 1 {
			m.Repeats = max(m.Repeats, n)
		}
	}
	if m.Parts > 0 { // single parts of a long message are often sent twice, that is nothing to tell
		m.Repeats = 0
	}
	decoded, meta := "", map[string]string{}
	for _, ev := range g.events {
		for k, v := range ev.Meta {
			meta[k] = v
		}
		if d := ev.Meta["decoded"]; d != "" {
			decoded = d
		}
	}
	read(&m, raw, decoded, meta)
	gone := ""
	if len(missing) > 0 {
		gone = lost(missing)
	}
	if !g.ended {
		gone = join2(gone, noEnd)
	}
	if m.fault != nil {
		m.fault.lost = gone
	} else {
		m.Note = join2(m.Note, gone)
	}
	return m
}

const noEnd = "The end of the message was not received."

func lost(missing []int) string {
	if len(missing) == 1 {
		return "Part " + itoa(missing[0]+1) + " of the message was not received."
	}
	if len(missing) == 2 {
		return "Parts " + itoa(missing[0]+1) + " and " + itoa(missing[1]+1) + " of the message were not received."
	}
	if missing[len(missing)-1]-missing[0] == len(missing)-1 {
		return "Parts " + itoa(missing[0]+1) + " to " + itoa(missing[len(missing)-1]+1) + " of the message were not received."
	}
	return itoa(len(missing)) + " parts of the message were not received."
}

func join2(a, b string) string { return strings.TrimSpace(a + " " + b) }
