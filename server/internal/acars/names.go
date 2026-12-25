package acars

import (
	"encoding/json"
	"math"
	"strings"
	"sync"

	"github.com/linsderos/linsder/server/web"
)

// Labels say what a message is about. They are the two characters in front of every message.
var labels = map[string]string{
	"H1": "System report", "H2": "Weather report", "H3": "Icing report", "HX": "Undelivered message",
	"SA": "Radio link status", "SQ": "Ground station ident", "S1": "Network statistics", "S2": "Radio performance report", "S3": "Equipment list",
	"Q0": "Link test", "Q1": "Departure and arrival times", "Q2": "Expected arrival", "Q3": "Clock update", "Q4": "Voice channel busy", "Q5": "Message could not be handled",
	"Q6": "Change from voice to data", "Q7": "Delay", "QA": "Left the gate", "QB": "Took off", "QC": "Landed", "QD": "At the gate", "QE": "Left the gate", "QF": "Took off",
	"QG": "Left and returned to the gate", "QH": "Left the gate", "QK": "Landed", "QL": "Arrival", "QM": "Arrival", "QN": "Diversion", "QP": "Left the gate", "QQ": "Took off",
	"QR": "Landed", "QS": "At the gate", "QT": "Left and returned to the gate", "QX": "Message could not be handled",
	"10": "Airline message", "51": "Time request", "52": "Time request", "54": "Request for a voice call", "57": "Position report",
	"5D": "Request for airport information (ATIS)", "5P": "Radio link paused", "5R": "Position report", "5U": "Weather request", "5V": "Radio link change", "5Y": "New expected arrival", "5Z": "Airline message",
	"7A": "Engine data", "7B": "Message from the crew",
	"A0": "Airport information service", "A1": "Oceanic clearance", "A3": "Departure clearance", "A4": "Departure clearance confirmed", "A5": "Position asked for", "A6": "Tracking contract (ADS-C)",
	"A7": "Text from air traffic control", "A8": "Departure slot", "A9": "Airport information (ATIS)", "AA": "Message from the controller", "B1": "Request for an oceanic clearance",
	"B2": "Oceanic clearance read back", "B3": "Request for a departure clearance", "B4": "Departure clearance confirmed", "B5": "Position report", "B6": "Position report (ADS-C)",
	"B7": "Text to air traffic control", "B8": "Request for a departure slot", "B9": "Request for airport information (ATIS)", "BA": "Message to the controller",
	"C0": "To the cockpit printer", "C1": "To the cockpit printer", "F3": "Radio status", "M1": "Departure", "M2": "Arrival", "M3": "Return to the gate", "M4": "Return in flight",
	"RA": "Command or answer", "RB": "Answer to a command",
}

// Labels of messages that only keep the radio link running.
var linkLabels = map[string]bool{"Q0": true, "SA": true, "SQ": true, "5V": true, "5P": true, "S1": true, "S2": true, "F3": true, "Q3": true, "Q5": true, "QX": true, "HX": true}

func isAck(l string) bool { return strings.HasPrefix(l, "_") }

func labelTitle(l string) string {
	if isAck(l) {
		return "Acknowledgement"
	}
	if t := labels[l]; t != "" {
		return t
	}
	if len(l) == 2 && l[0] >= '1' && l[0] <= '8' {
		return "Airline message"
	}
	return "Message"
}

// Airlines by the two characters at the start of the flight number.
var airlines = map[string]string{
	"3O": "Air Arabia Maroc", "5X": "UPS", "6E": "IndiGo", "7C": "Jeju Air", "A3": "Aegean", "A9": "Georgian Airways", "AA": "American Airlines", "AC": "Air Canada", "AF": "Air France",
	"AH": "Air Algérie", "AI": "Air India", "AK": "AirAsia", "AM": "Aeroméxico", "AR": "Aerolíneas Argentinas", "AS": "Alaska Airlines", "AT": "Royal Air Maroc", "AV": "Avianca", "AY": "Finnair",
	"AZ": "ITA Airways", "B2": "Belavia", "B6": "JetBlue", "BA": "British Airways", "BG": "Biman", "BI": "Royal Brunei", "BR": "EVA Air", "BT": "airBaltic", "BY": "TUI Airways", "BZ": "Bluebird Airways",
	"CA": "Air China", "CI": "China Airlines", "CM": "Copa", "CV": "Cargolux", "CX": "Cathay Pacific", "CZ": "China Southern", "D0": "DHL Air", "D8": "Norwegian", "DE": "Condor", "DL": "Delta", "DV": "SCAT",
	"DY": "Norwegian", "EI": "Aer Lingus", "EK": "Emirates", "ET": "Ethiopian", "EW": "Eurowings", "EY": "Etihad", "F9": "Frontier", "FB": "Bulgaria Air", "FI": "Icelandair", "FR": "Ryanair", "FX": "FedEx",
	"FZ": "flydubai", "G9": "Air Arabia", "GA": "Garuda", "GF": "Gulf Air", "HA": "Hawaiian", "HU": "Hainan Airlines", "HV": "Transavia", "HY": "Uzbekistan Airways", "IA": "Iraqi Airways", "IB": "Iberia",
	"IR": "Iran Air", "IZ": "Arkia", "J2": "Azerbaijan Airlines", "J9": "Jazeera", "JL": "Japan Airlines", "JQ": "Jetstar", "JU": "Air Serbia", "KC": "Air Astana", "KE": "Korean Air", "KL": "KLM",
	"KQ": "Kenya Airways", "KU": "Kuwait Airways", "LA": "LATAM", "LG": "Luxair", "LH": "Lufthansa", "LO": "LOT", "LS": "Jet2", "LX": "Swiss", "LY": "El Al", "ME": "Middle East Airlines",
	"MH": "Malaysia Airlines", "MS": "EgyptAir", "MU": "China Eastern", "NH": "ANA", "NK": "Spirit", "NZ": "Air New Zealand", "OA": "Olympic Air", "OS": "Austrian", "OU": "Croatia Airlines", "OV": "SalamAir",
	"OZ": "Asiana", "PC": "Pegasus", "PD": "Porter", "PK": "PIA", "PR": "Philippine Airlines", "PS": "Ukraine International", "QF": "Qantas", "QR": "Qatar Airways", "QY": "DHL", "RJ": "Royal Jordanian",
	"RO": "TAROM", "RX": "Riyadh Air", "S7": "S7 Airlines", "SA": "South African", "SK": "SAS", "SN": "Brussels Airlines", "SQ": "Singapore Airlines", "SU": "Aeroflot", "SV": "Saudia", "TB": "TUI fly Belgium",
	"TG": "Thai Airways", "TK": "Turkish Airlines", "TO": "Transavia France", "TP": "TAP", "TR": "Scoot", "TS": "Air Transat", "TU": "Tunisair", "U2": "easyJet", "UA": "United", "UL": "SriLankan",
	"UX": "Air Europa", "V7": "Volotea", "VA": "Virgin Australia", "VF": "AJet", "VN": "Vietnam Airlines", "VS": "Virgin Atlantic", "VY": "Vueling", "W4": "Wizz Air", "W6": "Wizz Air", "W9": "Wizz Air",
	"WB": "RwandAir", "WN": "Southwest", "WS": "WestJet", "WY": "Oman Air", "X3": "TUIfly", "XQ": "SunExpress", "XY": "flynas",
}

func airline(flight string) string {
	if len(flight) < 4 {
		return ""
	}
	return airlines[flight[:2]]
}

// Chapters of the numbering that all aircraft manuals share (ATA 100).
var chapters = map[string]string{
	"21": "Air conditioning", "22": "Autopilot", "23": "Communications", "24": "Electrical power", "25": "Cabin equipment", "26": "Fire protection", "27": "Flight controls", "28": "Fuel", "29": "Hydraulics",
	"30": "Ice and rain protection", "31": "Displays and recording", "32": "Landing gear", "33": "Lights", "34": "Navigation", "35": "Oxygen", "36": "Bleed air", "38": "Water and waste",
	"42": "Central computers", "44": "Cabin systems", "45": "Maintenance system", "46": "Information systems", "47": "Fuel tank protection", "49": "Auxiliary power unit", "52": "Doors", "53": "Fuselage",
	"54": "Engine mounts", "55": "Tail", "56": "Windows", "57": "Wings", "70": "Engines", "71": "Engines", "72": "Engines", "73": "Engine fuel", "74": "Ignition", "75": "Engine air", "76": "Engine controls",
	"77": "Engine instruments", "78": "Thrust reversers", "79": "Engine oil", "80": "Engine start",
}

// Airport is one line of the list that the station's map uses too.
type Airport struct {
	Code, City string
	Lat, Lon   float64
}

var airports = sync.OnceValue(func() map[string]Airport {
	var rows [][]any
	raw, err := web.StaticFS.ReadFile("static/geo/airports.json")
	if err != nil || json.Unmarshal(raw, &rows) != nil {
		return nil
	}
	m := make(map[string]Airport, len(rows))
	for _, r := range rows {
		if len(r) < 5 {
			continue
		}
		code, _ := r[0].(string)
		city, _ := r[2].(string)
		city, _, _ = strings.Cut(city, " (")
		lat, _ := r[3].(float64)
		lon, _ := r[4].(float64)
		m[code] = Airport{code, city, lat, lon}
	}
	return m
})

func known(code string) bool { _, ok := airports()[code]; return ok }

// place writes an airport the way people say it, with its code.
func place(code string) string {
	if a, ok := airports()[code]; ok && a.City != "" {
		return a.City + " (" + code + ")"
	}
	return code
}

var winds = []string{"north", "north-east", "east", "south-east", "south", "south-west", "west", "north-west"}

func compass(deg float64) string { return winds[int(math.Mod(deg+382.5, 360)/45)%8] }

// near says where a position is, seen from the closest airport town.
func near(lat, lon float64) string {
	best, bd, rad := Airport{}, 400.0, math.Pi/180
	var dx, dy float64
	for _, a := range airports() {
		y := (lat - a.Lat) * 111.2
		if math.Abs(y) > bd {
			continue
		}
		x := math.Mod(lon-a.Lon+540, 360) - 180
		x *= 111.2 * math.Cos((lat+a.Lat)/2*rad)
		if d := math.Hypot(x, y); d < bd || (d == bd && a.Code < best.Code) {
			best, bd, dx, dy = a, d, x, y
		}
	}
	if best.City == "" {
		return ""
	}
	if bd < 8 {
		return "over " + best.City
	}
	return thousands(int(math.Round(bd))) + " km " + compass(math.Atan2(dx, dy)/rad+360) + " of " + best.City
}
