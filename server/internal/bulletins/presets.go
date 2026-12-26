package bulletins

// Preset is one curated HF text/telemetry broadcast frequency.
type Preset struct {
	ID       string  `json:"id"`
	Mode     string  `json:"mode"` // navtex, rtty, cw
	Name     string  `json:"name"`
	FreqMHz  float64 `json:"freq_mhz"`
	Baud     float64 `json:"baud,omitempty"`
	ShiftHz  float64 `json:"shift_hz,omitempty"`
	Reverse  bool    `json:"reverse,omitempty"`
	CenterHz float64 `json:"center_hz"`
	Note     string  `json:"note,omitempty"`
}

// Presets lists standard marine & amateur HF bulletin frequencies.
var Presets = []Preset{
	{ID: "navtex-518", Mode: "navtex", Name: "NAVTEX International (English)", FreqMHz: 0.518, Baud: 100, ShiftHz: 170, CenterHz: 1000, Note: "4-hour regional slots, SITOR-B/FEC"},
	{ID: "navtex-42095", Mode: "navtex", Name: "NAVTEX Tropical HF", FreqMHz: 4.2095, Baud: 100, ShiftHz: 170, CenterHz: 1000, Note: "HF long-range SITOR-B"},
	{ID: "navtex-490", Mode: "navtex", Name: "NAVTEX National (490 kHz)", FreqMHz: 0.490, Baud: 100, ShiftHz: 170, CenterHz: 1000, Note: "Below RTL-SDR Blog V4 500 kHz floor; needs LF converter"},
	{ID: "dwd-4583", Mode: "rtty", Name: "DWD Pinneberg RTTY (night)", FreqMHz: 4.583, Baud: 50, ShiftHz: 450, CenterHz: 1500, Note: "50 baud, 450 Hz shift, marine forecasts & SYNOP"},
	{ID: "dwd-7646", Mode: "rtty", Name: "DWD Pinneberg RTTY (all-day)", FreqMHz: 7.646, Baud: 50, ShiftHz: 450, CenterHz: 1500, Note: "50 baud, 450 Hz shift"},
	{ID: "dwd-101008", Mode: "rtty", Name: "DWD Pinneberg RTTY (day)", FreqMHz: 10.1008, Baud: 50, ShiftHz: 450, CenterHz: 1500, Note: "50 baud, 450 Hz shift"},
	{ID: "dwd-11039", Mode: "rtty", Name: "DWD Pinneberg RTTY (midday)", FreqMHz: 11.039, Baud: 50, ShiftHz: 450, CenterHz: 1500, Note: "50 baud, 450 Hz shift"},
	{ID: "dwd-144673", Mode: "rtty", Name: "DWD Pinneberg RTTY (solar high)", FreqMHz: 14.4673, Baud: 50, ShiftHz: 450, CenterHz: 1500, Note: "50 baud, 450 Hz shift"},
	{ID: "dwd-1473", Mode: "rtty", Name: "DWD LW RTTY (147.3 kHz)", FreqMHz: 0.1473, Baud: 50, ShiftHz: 85, CenterHz: 1000, Note: "Below 500 kHz; needs external LF/VLF converter"},
	{ID: "ham-rtty-40", Mode: "rtty", Name: "40m Amateur RTTY", FreqMHz: 7.040, Baud: 45.45, ShiftHz: 170, CenterHz: 1500, Note: "45.45 baud, 170 Hz shift"},
	{ID: "ham-rtty-20", Mode: "rtty", Name: "20m Amateur RTTY", FreqMHz: 14.085, Baud: 45.45, ShiftHz: 170, CenterHz: 1500, Note: "45.45 baud, 170 Hz shift"},
	{ID: "cw-40-qrp", Mode: "cw", Name: "40m CW Calling / Bulletins", FreqMHz: 7.030, CenterHz: 700, Note: "Adaptive WPM Morse decoder"},
	{ID: "cw-30-qrp", Mode: "cw", Name: "30m CW Calling", FreqMHz: 10.116, CenterHz: 700, Note: "Adaptive WPM Morse decoder"},
	{ID: "cw-20-qrp", Mode: "cw", Name: "20m CW Calling", FreqMHz: 14.060, CenterHz: 700, Note: "Adaptive WPM Morse decoder"},
	{ID: "cw-14100", Mode: "cw", Name: "20m NCDXF Beacon (CW)", FreqMHz: 14.100, CenterHz: 700, Note: "10-second beacon rotation"},
}

// NAVTEXCategory translates the second header character (B2) of ZCZC B1B2B3B4.
func NAVTEXCategory(header string) (category string, alert bool) {
	if len(header) < 2 {
		return "General bulletin", false
	}
	switch header[1] {
	case 'A':
		return "Navigational warning", true
	case 'B':
		return "Meteorological warning", true
	case 'C':
		return "Ice report", false
	case 'D':
		return "Search & rescue / piracy", true
	case 'E':
		return "Meteorological forecast", false
	case 'F':
		return "Pilot service message", false
	case 'G':
		return "AIS message", false
	case 'H':
		return "LORAN message", false
	case 'J':
		return "GNSS / Satnav status", false
	case 'K':
		return "Other electronic navaid", false
	case 'L':
		return "Navigational warning (extra)", true
	case 'V':
		return "Notice to fishermen", false
	case 'Z':
		return "No message on hand", false
	default:
		return "Coastal bulletin", false
	}
}
