package radiofax

import (
	"math"
	"sort"
	"time"

	"github.com/linsderos/linsder/server/internal/astro"
	"github.com/linsderos/linsder/server/internal/spacewx"
)

// Slot defines one scheduled UTC broadcast window.
type Slot struct {
	Hour        int    `json:"hour"`
	Minute      int    `json:"minute"`
	DurationMin int    `json:"duration_min"`
	Label       string `json:"label"`
}

// Station describes a marine HF WEFAX broadcaster.
// Coordinates are intentionally rounded to 2 decimal places.
type Station struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Callsign string    `json:"callsign"`
	Region   string    `json:"region"`
	Lat      float64   `json:"lat"`
	Lon      float64   `json:"lon"`
	FreqsMHz []float64 `json:"freqs_mhz"` // carrier frequencies; dial USB = carrier - 1.9 kHz
	IOC      int       `json:"ioc"`
	LPM      int       `json:"lpm"`
	Slots    []Slot    `json:"slots"`
}

// Stations is the built-in offline marine HF WEFAX directory.
var Stations = []Station{
	{
		ID: "dwd-pinneberg", Name: "DWD Pinneberg", Callsign: "DDH3/DDK", Region: "Europe / N. Atlantic",
		Lat: 53.68, Lon: 9.76, FreqsMHz: []float64{3.855, 7.880, 13.8825}, IOC: 576, LPM: 120,
		Slots: []Slot{
			{Hour: 3, Minute: 40, DurationMin: 18, Label: "Surface analysis"},
			{Hour: 7, Minute: 30, DurationMin: 18, Label: "Wind & wave forecast"},
			{Hour: 9, Minute: 40, DurationMin: 18, Label: "Surface analysis"},
			{Hour: 15, Minute: 30, DurationMin: 18, Label: "Surface prognosis"},
			{Hour: 19, Minute: 40, DurationMin: 18, Label: "Surface & fronts"},
			{Hour: 21, Minute: 40, DurationMin: 18, Label: "North Atlantic wave"},
		},
	},
	{
		ID: "gya-northwood", Name: "Royal Navy Northwood", Callsign: "GYA", Region: "UK / N. Atlantic",
		Lat: 51.61, Lon: -0.42, FreqsMHz: []float64{2.6185, 4.610, 8.040, 11.0865}, IOC: 576, LPM: 120,
		Slots: []Slot{
			{Hour: 1, Minute: 10, DurationMin: 18, Label: "Surface analysis"},
			{Hour: 6, Minute: 0, DurationMin: 18, Label: "Gale / frontal chart"},
			{Hour: 12, Minute: 0, DurationMin: 18, Label: "Surface analysis"},
			{Hour: 18, Minute: 0, DurationMin: 18, Label: "24h prognosis"},
		},
	},
	{
		ID: "nmf-boston", Name: "USCG Boston", Callsign: "NMF", Region: "W. Atlantic",
		Lat: 41.71, Lon: -70.50, FreqsMHz: []float64{4.235, 6.3405, 9.110, 12.750}, IOC: 576, LPM: 120,
		Slots: []Slot{
			{Hour: 2, Minute: 40, DurationMin: 16, Label: "Atlantic surface"},
			{Hour: 8, Minute: 40, DurationMin: 16, Label: "Wind / wave 24h"},
			{Hour: 14, Minute: 40, DurationMin: 16, Label: "Atlantic surface"},
			{Hour: 20, Minute: 40, DurationMin: 16, Label: "48h sea state"},
		},
	},
	{
		ID: "nmc-ptreyes", Name: "USCG Point Reyes", Callsign: "NMC", Region: "E. Pacific",
		Lat: 38.10, Lon: -122.95, FreqsMHz: []float64{4.346, 8.682, 12.786, 17.1512}, IOC: 576, LPM: 120,
		Slots: []Slot{
			{Hour: 1, Minute: 40, DurationMin: 16, Label: "NE Pacific surface"},
			{Hour: 7, Minute: 40, DurationMin: 16, Label: "Wind / wave forecast"},
			{Hour: 13, Minute: 40, DurationMin: 16, Label: "NE Pacific surface"},
			{Hour: 19, Minute: 40, DurationMin: 16, Label: "500 hPa analysis"},
		},
	},
	{
		ID: "nmg-neworleans", Name: "USCG New Orleans", Callsign: "NMG", Region: "Gulf / Caribbean",
		Lat: 29.89, Lon: -90.00, FreqsMHz: []float64{4.3179, 8.5039, 12.7899, 17.1464}, IOC: 576, LPM: 120,
		Slots: []Slot{
			{Hour: 3, Minute: 0, DurationMin: 15, Label: "Gulf surface analysis"},
			{Hour: 9, Minute: 0, DurationMin: 15, Label: "Tropical outlook"},
			{Hour: 15, Minute: 0, DurationMin: 15, Label: "Gulf wind / wave"},
			{Hour: 21, Minute: 0, DurationMin: 15, Label: "Caribbean surface"},
		},
	},
	{
		ID: "noj-kodiak", Name: "USCG Kodiak", Callsign: "NOJ", Region: "N. Pacific / Alaska",
		Lat: 57.79, Lon: -152.32, FreqsMHz: []float64{4.298, 8.459, 12.4125}, IOC: 576, LPM: 120,
		Slots: []Slot{
			{Hour: 4, Minute: 0, DurationMin: 16, Label: "Bering surface"},
			{Hour: 10, Minute: 0, DurationMin: 16, Label: "Sea ice / wave"},
			{Hour: 16, Minute: 0, DurationMin: 16, Label: "North Pacific surface"},
			{Hour: 22, Minute: 0, DurationMin: 16, Label: "48h prognosis"},
		},
	},
	{
		ID: "jmh-tokyo", Name: "JMA Tokyo", Callsign: "JMH", Region: "W. Pacific / Japan",
		Lat: 35.67, Lon: 139.77, FreqsMHz: []float64{3.6225, 7.795, 13.9885}, IOC: 576, LPM: 120,
		Slots: []Slot{
			{Hour: 2, Minute: 20, DurationMin: 18, Label: "Asia surface analysis"},
			{Hour: 8, Minute: 20, DurationMin: 18, Label: "Wave forecast"},
			{Hour: 14, Minute: 20, DurationMin: 18, Label: "Asia surface analysis"},
			{Hour: 20, Minute: 20, DurationMin: 18, Label: "Surface prognosis"},
		},
	},
	{
		ID: "vmw-wiluna", Name: "BoM Wiluna", Callsign: "VMW", Region: "Indian Ocean / W. Australia",
		Lat: -26.60, Lon: 120.23, FreqsMHz: []float64{5.755, 7.535, 10.555, 15.615, 18.060}, IOC: 576, LPM: 120,
		Slots: []Slot{
			{Hour: 0, Minute: 15, DurationMin: 16, Label: "MSL analysis"},
			{Hour: 6, Minute: 15, DurationMin: 16, Label: "Wind & wave"},
			{Hour: 12, Minute: 15, DurationMin: 16, Label: "MSL analysis"},
			{Hour: 18, Minute: 15, DurationMin: 16, Label: "High seas prognosis"},
		},
	},
	{
		ID: "vmc-charleville", Name: "BoM Charleville", Callsign: "VMC", Region: "SW Pacific / E. Australia",
		Lat: -26.41, Lon: 146.25, FreqsMHz: []float64{2.628, 5.100, 11.030, 13.920, 20.469}, IOC: 576, LPM: 120,
		Slots: []Slot{
			{Hour: 0, Minute: 30, DurationMin: 16, Label: "Tasman surface"},
			{Hour: 6, Minute: 30, DurationMin: 16, Label: "Wind / swell"},
			{Hour: 12, Minute: 30, DurationMin: 16, Label: "SW Pacific analysis"},
			{Hour: 18, Minute: 30, DurationMin: 16, Label: "Forecast chart"},
		},
	},
	{
		ID: "zkj-wellington", Name: "MetService Wellington", Callsign: "ZKJ", Region: "South Pacific / NZ",
		Lat: -41.29, Lon: 174.78, FreqsMHz: []float64{5.807, 9.459, 13.5505, 16.3401}, IOC: 576, LPM: 120,
		Slots: []Slot{
			{Hour: 1, Minute: 0, DurationMin: 16, Label: "NZ surface analysis"},
			{Hour: 7, Minute: 0, DurationMin: 16, Label: "Southern Ocean wave"},
			{Hour: 13, Minute: 0, DurationMin: 16, Label: "NZ surface analysis"},
			{Hour: 19, Minute: 0, DurationMin: 16, Label: "36h prognosis"},
		},
	},
}

func FindStation(id string) (Station, bool) {
	for _, s := range Stations {
		if s.ID == id {
			return s, true
		}
	}
	return Station{}, false
}

func haversineKm(la1, lo1, la2, lo2 float64) float64 {
	const r = math.Pi / 180
	a := math.Pow(math.Sin((la2-la1)*r/2), 2) + math.Cos(la1*r)*math.Cos(la2*r)*math.Pow(math.Sin((lo2-lo1)*r/2), 2)
	return 12742 * math.Asin(math.Min(1, math.Sqrt(a)))
}

// NearestStations returns up to limit WEFAX stations ordered by great-circle distance.
func NearestStations(lat, lon float64, limit int) []Station {
	cp := append([]Station(nil), Stations...)
	if lat != 0 || lon != 0 {
		sort.Slice(cp, func(i, j int) bool {
			return haversineKm(lat, lon, cp[i].Lat, cp[i].Lon) < haversineKm(lat, lon, cp[j].Lat, cp[j].Lon)
		})
	}
	if limit > 0 && len(cp) > limit {
		return cp[:limit]
	}
	return cp
}

func nearestBandName(mhz float64) string {
	switch {
	case mhz < 5.0:
		return "80m"
	case mhz < 8.5:
		return "40m"
	case mhz < 12.0:
		return "30m"
	case mhz < 16.5:
		return "20m"
	default:
		return "15m"
	}
}

func bandScore(bands []spacewx.Band, name string, day bool) (int, string) {
	for _, b := range bands {
		if b.Name == name {
			g := b.Night
			if day {
				g = b.Day
			}
			switch g {
			case "good":
				return 4, g
			case "fair":
				return 3, g
			case "poor":
				return 1, g
			case "closed":
				return 0, g
			}
		}
	}
	return 2, ""
}

// PickBestFreq selects the strongest expected HF channel for a station at time t
// using solar elevation at the path midpoint plus NOAA space-weather band estimates.
func PickBestFreq(freqs []float64, t time.Time, stLat, stLon, txLat, txLon float64, bands []spacewx.Band) (float64, string) {
	if len(freqs) == 0 {
		return 0, ""
	}
	if len(freqs) == 1 {
		return freqs[0], "only channel"
	}
	midLat, midLon := stLat, stLon
	if (txLat != 0 || txLon != 0) && (stLat != 0 || stLon != 0) {
		midLat = (stLat + txLat) / 2
		midLon = (stLon + txLon) / 2
	}
	sunAlt := astro.SunAltAz(t.UTC(), midLat, midLon).Alt
	day := sunAlt > 4
	twilight := sunAlt > -8 && sunAlt <= 4

	var bestF float64
	bestScore := -1
	bestReason := ""
	for _, f := range freqs {
		band := nearestBandName(f)
		score, grade := bandScore(bands, band, day)
		// Diurnal HF MUF heuristic on top of space-weather grade.
		switch {
		case day && f >= 7.0 && f <= 14.5:
			score += 3
		case day && f > 14.5:
			score += 2
		case twilight && f >= 5.5 && f <= 10.5:
			score += 3
		case !day && !twilight && f <= 6.5:
			score += 3
		case !day && !twilight && f <= 9.5:
			score += 1
		}
		if score > bestScore {
			bestScore = score
			bestF = f
			when := "night"
			if day {
				when = "day"
			} else if twilight {
				when = "twilight"
			}
			if grade != "" {
				bestReason = when + ", " + band + " " + grade
			} else {
				bestReason = when + " path estimate"
			}
		}
	}
	return bestF, bestReason
}
