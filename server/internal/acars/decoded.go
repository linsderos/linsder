package acars

import (
	"bytes"
	"encoding/json"
	"strings"
)

// node is JSON with its order kept, because the values fill the blanks of a sentence in order.
type node struct {
	key  string
	val  any
	kids []*node
}

func parse(raw string) *node {
	d := json.NewDecoder(bytes.NewReader([]byte(raw)))
	d.UseNumber()
	n, depth := (*node)(nil), 0
	var value func(key string) (*node, bool)
	value = func(key string) (*node, bool) {
		t, err := d.Token()
		if err != nil {
			return nil, false
		}
		x := &node{key: key}
		del, ok := t.(json.Delim)
		if !ok {
			x.val = t
			return x, true
		}
		if depth++; depth > 60 {
			return nil, false
		}
		for d.More() {
			k := ""
			if del == '{' {
				kt, err := d.Token()
				if err != nil {
					return nil, false
				}
				k, _ = kt.(string)
			}
			c, ok := value(k)
			if !ok {
				return nil, false
			}
			x.kids = append(x.kids, c)
		}
		depth--
		_, err = d.Token()
		return x, err == nil
	}
	n, ok := value("")
	if !ok {
		return nil
	}
	return n
}

func (n *node) get(key string) *node {
	if n != nil {
		for _, k := range n.kids {
			if k.key == key {
				return k
			}
		}
	}
	return nil
}

func (n *node) find(key string) *node {
	if n == nil {
		return nil
	}
	for _, k := range n.kids {
		if k.key == key {
			return k
		}
		if f := k.find(key); f != nil {
			return f
		}
	}
	return nil
}

func (n *node) str() string {
	if n == nil {
		return ""
	}
	switch v := n.val.(type) {
	case string:
		return strings.TrimSpace(v)
	case json.Number:
		return v.String()
	}
	return ""
}

func (n *node) num() float64 { return atof(n.str()) }

// values lists what fills the blanks: "350" with unit "FL", names, times.
func (n *node) values(out *[]string) {
	if v, u := n.get("val"), n.get("unit"); v != nil && u != nil {
		*out = append(*out, strings.TrimSpace(v.str()+" "+u.str()))
		return
	}
	if h, m := n.get("hour"), n.get("min"); h != nil && m != nil {
		*out = append(*out, two(h.str())+":"+two(m.str()))
		return
	}
	for _, k := range n.kids {
		if k.key == "choice" || k.key == "choice_label" {
			continue
		}
		if len(k.kids) > 0 {
			k.values(out)
		} else if s := k.str(); s != "" {
			*out = append(*out, s)
		}
	}
}

func two(s string) string {
	if len(s) == 1 {
		return "0" + s
	}
	return s
}

// phrases collects the standard sentences between pilots and controllers.
func (n *node) phrases(out *[]string) {
	label, choice := n.get("choice_label").str(), n.get("choice").str()
	if label != "" && (strings.HasPrefix(choice, "uM") || strings.HasPrefix(choice, "dM")) {
		var v []string
		if d := n.get("data"); d != nil {
			if d.str() != "" {
				v = append(v, d.str())
			}
			d.values(&v)
		}
		for i := 0; ; {
			a := strings.IndexByte(label, '[')
			b := strings.IndexByte(label, ']')
			if a < 0 || b < a {
				if i < len(v) {
					label += " " + strings.Join(v[i:], " ")
				}
				break
			}
			fill := "…"
			if i < len(v) {
				fill = v[i]
				i++
				if strings.IndexByte(label[b+1:], '[') < 0 && i < len(v) { // the last blank takes the rest
					fill += " " + strings.Join(v[i:], " ")
					i = len(v)
				}
			}
			label = label[:a] + fill + label[b+1:]
		}
		*out = append(*out, label)
		return
	}
	for _, k := range n.kids {
		k.phrases(out)
	}
}

// readDecoded explains what libacars has unpacked: link status, controller messages, tracking.
func readDecoded(m *Message, raw string) bool {
	if raw == "" {
		return false
	}
	n := parse(raw)
	if n == nil {
		return false
	}
	if n.find("media-adv") != nil {
		return false // readLink does this from the text
	}
	var p []string
	n.phrases(&p)
	if len(p) > 0 {
		m.Kind = "control"
		m.Title = "Message to the controller"
		if m.Label == "AA" || n.find("atc_uplink_msg") != nil {
			m.Title = "Message from the controller"
		}
		m.Text = strings.Join(p, ". ") + "."
		return true
	}
	if a := n.find("adsc"); a != nil {
		m.Kind, m.Title = "position", "Position report for air traffic control"
		var pos *node
		var look func(x *node)
		look = func(x *node) {
			if pos == nil && x.get("lat") != nil && x.get("lon") != nil && x.get("ts_sec") != nil {
				pos = x
			}
			for _, k := range x.kids {
				look(k)
			}
		}
		look(a)
		if pos == nil {
			m.Kind, m.Title = "control", "Tracking contract (ADS-C)"
			m.Text = "Air traffic control and the aircraft agree on automatic position reports."
			return true
		}
		m.at(pos.get("lat").num(), pos.get("lon").num())
		m.position("", int(pos.get("alt").num()), "")
		if w := a.find("wind_spd_kts"); w != nil {
			m.fact("Wind", wind(int(a.find("wind_dir_true_deg").num()+360.5)%360, int(w.num()+0.5)))
		}
		if c := a.find("temp_c"); c != nil {
			m.fact("Temperature", degrees(c.num()))
		}
		if s := a.find("gnd_spd_kts"); s != nil {
			m.fact("Speed over ground", itoa(int(s.num()+0.5))+" kt")
		}
		return true
	}
	return false
}
