package sats

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Element is one satellite's orbital data.
type Element struct {
	NORAD   int       `json:"norad"`
	Name    string    `json:"name"`
	L1      string    `json:"l1"`
	L2      string    `json:"l2"`
	Epoch   time.Time `json:"epoch"`
	Fetched time.Time `json:"fetched"`
	Source  string    `json:"source"`
}

// omm is CelesTrak's JSON form (CCSDS orbit mean-elements message). Classic
// two-line files cannot carry the six-digit catalogue numbers of new satellites.
type omm struct {
	Name     string  `json:"OBJECT_NAME"`
	ID       string  `json:"OBJECT_ID"`
	Epoch    string  `json:"EPOCH"`
	MM       float64 `json:"MEAN_MOTION"`
	Ecc      float64 `json:"ECCENTRICITY"`
	Inc      float64 `json:"INCLINATION"`
	Node     float64 `json:"RA_OF_ASC_NODE"`
	Peri     float64 `json:"ARG_OF_PERICENTER"`
	MA       float64 `json:"MEAN_ANOMALY"`
	Class    string  `json:"CLASSIFICATION_TYPE"`
	NORAD    int     `json:"NORAD_CAT_ID"`
	ElSet    int     `json:"ELEMENT_SET_NO"`
	Rev      int     `json:"REV_AT_EPOCH"`
	BStar    float64 `json:"BSTAR"`
	MMDot    float64 `json:"MEAN_MOTION_DOT"`
	MMDotDot float64 `json:"MEAN_MOTION_DDOT"`
}

// tleExp writes the "implied decimal point" notation of a TLE: 3.07e-05 -> " 30700-4".
func tleExp(v float64) string {
	if v == 0 || math.IsNaN(v) {
		return " 00000+0"
	}
	sign := " "
	if v < 0 {
		sign, v = "-", -v
	}
	exp := int(math.Floor(math.Log10(v))) + 1
	mant := int(math.Round(v / math.Pow10(exp) * 1e5))
	if mant >= 100000 {
		mant /= 10
		exp++
	}
	if exp < -9 {
		return " 00000+0"
	}
	es := "+"
	if exp < 0 || exp == 0 {
		es = "-"
	}
	if exp < 0 {
		exp = -exp
	}
	return fmt.Sprintf("%s%05d%s%d", sign, mant, es, exp%10)
}

func (m omm) tle() (l1, l2 string, epoch time.Time, err error) {
	bad := errors.New("incomplete orbital record")
	for _, layout := range []string{"2006-01-02T15:04:05.999999", "2006-01-02T15:04:05"} {
		if epoch, err = time.Parse(layout, strings.TrimSuffix(m.Epoch, "Z")); err == nil {
			break
		}
	}
	if err != nil {
		return "", "", epoch, bad
	}
	if m.NORAD <= 0 || m.MM < 0.05 || m.MM > 18 || m.Ecc < 0 || m.Ecc >= 1 || m.Inc < 0 || m.Inc > 180 {
		return "", "", epoch, bad
	}
	turn := func(v float64) string {
		v = math.Mod(math.Mod(v, 360)+360, 360)
		s := fmt.Sprintf("%8.4f", v)
		if s == "360.0000" {
			s = "  0.0000"
		}
		return s
	}
	id := "        "
	if len(m.ID) >= 9 && m.ID[4] == '-' {
		id = fmt.Sprintf("%-8s", m.ID[2:4]+m.ID[5:])
	}
	if len(id) != 8 {
		id = "        "
	}
	dot := fmt.Sprintf("%.8f", math.Abs(m.MMDot))
	if i := strings.IndexByte(dot, '.'); i >= 0 {
		dot = dot[i:]
	}
	ds := " "
	if m.MMDot < 0 {
		ds = "-"
	}
	num := m.NORAD % 100000
	l1 = fmt.Sprintf("1 %05dU %s %s %s%s %s %s 0 %4d", num, id, tleEpoch(epoch), ds, dot, tleExp(m.MMDotDot), tleExp(m.BStar), m.ElSet%10000)
	ecc := int(math.Round(m.Ecc * 1e7))
	if ecc > 9999999 {
		return "", "", epoch, bad
	}
	l2 = fmt.Sprintf("2 %05d %s %s %07d %s %s %11.8f%5d", num, turn(m.Inc), turn(m.Node), ecc, turn(m.Peri), turn(m.MA), m.MM, m.Rev%100000)
	if len(l1) != 68 || len(l2) != 68 {
		return "", "", epoch, bad
	}
	l1 += strconv.Itoa(checksum(l1 + "0"))
	l2 += strconv.Itoa(checksum(l2 + "0"))
	return l1, l2, epoch, nil
}

// parseOMM turns a CelesTrak JSON answer into checked elements.
func parseOMM(body []byte, now time.Time) ([]Element, error) {
	var list []omm
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, errors.New("answer is not orbital data")
	}
	var out []Element
	for _, m := range list {
		l1, l2, ep, err := m.tle()
		if err != nil {
			continue
		}
		if _, err := NewOrbit(l1, l2); err != nil {
			continue
		}
		out = append(out, Element{NORAD: m.NORAD, Name: strings.TrimSpace(m.Name), L1: l1, L2: l2, Epoch: ep, Fetched: now, Source: "CelesTrak"})
	}
	if len(out) == 0 {
		return nil, errors.New("answer holds no usable orbital data")
	}
	return out, nil
}

var errBlocked = errors.New("CelesTrak refused the request (asked too often); waiting before the next try")

var errNoOrbit = errors.New("no public orbit")

func httpGet(url string, limit int64) ([]byte, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; ground-station)")
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("no answer from " + req.URL.Host)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, errors.New("download from " + req.URL.Host + " was cut off")
	}
	switch resp.StatusCode {
	case 200:
		return body, nil
	case 403, 429:
		return nil, errBlocked
	case 404:
		return nil, errNoOrbit
	}
	return nil, fmt.Errorf("%s answered %d", req.URL.Host, resp.StatusCode)
}
