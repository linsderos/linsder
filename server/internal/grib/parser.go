package grib

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// Meta summarizes a vaulted GRIB1/GRIB2 file or Winlink text forecast.
type Meta struct {
	Kind       string     `json:"kind"` // grib1, grib2, text
	Edition    int        `json:"edition,omitempty"`
	Discipline int        `json:"discipline,omitempty"`
	CenterID   int        `json:"center_id,omitempty"`
	RefTime    *time.Time `json:"ref_time,omitempty"`
	Messages   int        `json:"messages,omitempty"`
	Summary    string     `json:"summary"`
}

// Inspect extracts lightweight header metadata from GRIB1/GRIB2 or plain-text forecasts.
func Inspect(filename string, data []byte) Meta {
	ext := strings.ToLower(filepath.Ext(filename))
	if ext == ".txt" || ext == ".eml" {
		first := strings.TrimSpace(string(data))
		if i := strings.IndexByte(first, '\n'); i >= 0 {
			first = strings.TrimSpace(first[:i])
		}
		if len(first) > 100 {
			first = first[:100] + "…"
		}
		if first == "" {
			first = "Text forecast"
		}
		return Meta{Kind: "text", Summary: first}
	}
	pos := 0
	var out Meta
	for pos+16 <= len(data) {
		idx := bytes.Index(data[pos:], []byte("GRIB"))
		if idx < 0 {
			break
		}
		start := pos + idx
		if start+16 > len(data) {
			break
		}
		ed := int(data[start+7])
		if ed != 1 && ed != 2 {
			pos = start + 4
			continue
		}
		var msgLen int
		if ed == 1 {
			msgLen = int(data[start+4])<<16 | int(data[start+5])<<8 | int(data[start+6])
		} else {
			if start+16 > len(data) {
				break
			}
			msgLen = int(binary.BigEndian.Uint64(data[start+8 : start+16]))
		}
		if out.Messages == 0 {
			out.Edition = ed
			out.Kind = fmt.Sprintf("grib%d", ed)
			if ed == 2 {
				out.Discipline = int(data[start+6])
				parseGRIB2Section1(data[start+16:], &out)
			} else if start+8+24 <= len(data) {
				parseGRIB1PDS(data[start+8:], &out)
			}
		}
		out.Messages++
		if msgLen > 16 && start+msgLen <= len(data) {
			pos = start + msgLen
		} else {
			pos = start + 16
		}
	}
	if out.Messages == 0 {
		return Meta{Kind: "unknown", Summary: "Binary file (no GRIB header found)"}
	}
	out.Summary = fmt.Sprintf("GRIB%d, %d message(s)", out.Edition, out.Messages)
	if out.CenterID == 7 {
		out.Summary += ", NOAA/NCEP"
	} else if out.CenterID == 98 {
		out.Summary += ", ECMWF"
	} else if out.CenterID == 78 {
		out.Summary += ", DWD"
	}
	if out.RefTime != nil {
		out.Summary += ", ref " + out.RefTime.UTC().Format("2006-01-02 15:04Z")
	}
	return out
}

func parseGRIB1PDS(pds []byte, m *Meta) {
	if len(pds) < 18 {
		return
	}
	m.CenterID = int(pds[4])
	year := int(pds[12])
	century := int(pds[24-1])
	if century == 0 {
		century = 21
	}
	fullYear := (century-1)*100 + year
	if year == 100 {
		fullYear = century * 100
	}
	month, day, hour, min := int(pds[13]), int(pds[14]), int(pds[15]), int(pds[16])
	if month >= 1 && month <= 12 && day >= 1 && day <= 31 {
		t := time.Date(fullYear, time.Month(month), day, hour, min, 0, 0, time.UTC)
		m.RefTime = &t
	}
}

func parseGRIB2Section1(sec []byte, m *Meta) {
	if len(sec) < 19 {
		return
	}
	secLen := int(binary.BigEndian.Uint32(sec[0:4]))
	if secLen < 19 || sec[4] != 1 {
		return
	}
	m.CenterID = int(binary.BigEndian.Uint16(sec[5:7]))
	year := int(binary.BigEndian.Uint16(sec[12:14]))
	month, day, hour, min := int(sec[14]), int(sec[15]), int(sec[16]), int(sec[17])
	if year >= 1970 && year <= 2100 && month >= 1 && month <= 12 && day >= 1 && day <= 31 {
		t := time.Date(year, time.Month(month), day, hour, min, 0, 0, time.UTC)
		m.RefTime = &t
	}
}

// AllowedExt checks upload/download extensions safely.
func AllowedExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".grb", ".grb2", ".grib", ".grib2", ".txt", ".eml":
		return true
	default:
		return false
	}
}
