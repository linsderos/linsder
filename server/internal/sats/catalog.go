package sats

// Link is one downlink of a satellite.
type Link struct {
	FreqMHz float64 `json:"freq_mhz"`
	UpMHz   float64 `json:"up_mhz,omitempty"`
	Mode    string  `json:"mode"`
	Baud    int     `json:"baud,omitempty"`
	Note    string  `json:"note,omitempty"`
}

// Sat is a catalogue entry. Kind groups the list in the UI:
// weather, aprs, fm, linear, data, image.
type Sat struct {
	NORAD int    `json:"norad"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Links []Link `json:"links"`
	Note  string `json:"note,omitempty"`
	// Receive names the radio mode that can decode it here: meteor, sat_aprs or "".
	Receive string `json:"receive,omitempty"`
	// Amsat lists its rows on the AMSAT live status page.
	Amsat []string `json:"-"`
}

// Catalog was checked on 2026-12-25 against CelesTrak (has an orbit), SatNOGS
// (active transmitter) and AMSAT (heard by listeners).
var Catalog = []Sat{
	// Weather images. The NOAA APT satellites (15, 18, 19) are switched off, so
	// Meteor LRPT is the image source on 137 MHz.
	{57166, "METEOR-M2 3", "weather", []Link{{FreqMHz: 137.9, Mode: "LRPT", Baud: 72000}, {FreqMHz: 137.1, Mode: "LRPT", Baud: 72000, Note: "backup"}}, "Weather images", "meteor", nil},
	{59051, "METEOR-M2 4", "weather", []Link{{FreqMHz: 137.9, Mode: "LRPT", Baud: 72000}, {FreqMHz: 137.1, Mode: "LRPT", Baud: 72000, Note: "backup"}}, "Weather images", "meteor", nil},
	{43013, "NOAA-20", "weather", nil, "X-band only: shown on the map, not receivable with this dongle", "", nil},
	{54234, "NOAA-21", "weather", nil, "X-band only: shown on the map, not receivable with this dongle", "", nil},
	{38771, "MetOp-B", "weather", nil, "1701.3 MHz AHRPT: needs a dish", "", nil},
	{43689, "MetOp-C", "weather", nil, "1701.3 MHz AHRPT: needs a dish", "", nil},

	// Packet relays on 2 m that this station can decode.
	{25544, "ISS (ZARYA)", "aprs", []Link{{FreqMHz: 145.825, UpMHz: 145.825, Mode: "APRS", Baud: 1200}, {FreqMHz: 145.8, UpMHz: 145.2, Mode: "FM voice", Note: "crew and SSTV events"}, {FreqMHz: 437.8, UpMHz: 145.99, Mode: "FM repeater"}}, "", "sat_aprs", []string{"ISS_[VHF_Digi]", "ISS_[UHF_Digi]", "ISS_[FM]", "ISS_[SSTV]"}},
	{59112, "SONATE-2", "aprs", []Link{{FreqMHz: 145.825, UpMHz: 145.825, Mode: "APRS", Baud: 1200}, {FreqMHz: 145.88, Mode: "SSTV"}}, "Very low orbit: it will burn up before long", "sat_aprs", []string{"SONATE-2_[VHF_Digi]", "SONATE-2_[SSTV]"}},
	{48274, "Tiangong (CSS)", "aprs", []Link{{FreqMHz: 145.825, UpMHz: 145.825, Mode: "APRS", Baud: 1200}, {FreqMHz: 145.985, UpMHz: 145.85, Mode: "FM voice", Note: "crew"}, {FreqMHz: 436.51, UpMHz: 435.05, Mode: "FM / SSTV"}}, "Amateur payload runs on schedule only", "sat_aprs", nil},
	{26931, "NO-44 (PCSAT)", "aprs", []Link{{FreqMHz: 145.825, UpMHz: 145.825, Mode: "APRS", Baud: 1200}}, "Battery is worn out: only heard in full sunlight", "sat_aprs", []string{"NO-44_[VHF_Digi]"}},
	{69880, "SCION-X", "aprs", []Link{{FreqMHz: 145.825, UpMHz: 145.825, Mode: "APRS", Baud: 1200}}, "New in 2026", "sat_aprs", []string{"SCION-X_[VHF_Digi]"}},
	{67683, "KNACKSAT-2", "aprs", []Link{{FreqMHz: 145.825, UpMHz: 145.825, Mode: "Packet", Baud: 9600}}, "Low orbit, 9600 baud", "sat_aprs", []string{"KNACKSAT-2_[VHF_Digi]"}},
	{101095, "AO-130 (ERMINAZ-2V)", "aprs", []Link{{FreqMHz: 145.92, UpMHz: 145.92, Mode: "Packet", Baud: 9600}}, "New in 2026", "sat_aprs", []string{"AO-130_[V/v_Digi]"}},
	{60237, "GRBBeta", "aprs", []Link{{FreqMHz: 145.935, UpMHz: 145.935, Mode: "Packet", Baud: 9600}, {FreqMHz: 436.785, UpMHz: 436.785, Mode: "Packet", Baud: 9600}}, "", "sat_aprs", []string{"GRBBeta_[VHF_Digi]", "GRBBeta_[UHF_Digi]"}},
	{69920, "Marina", "aprs", []Link{{FreqMHz: 145.925, UpMHz: 145.925, Mode: "Packet", Baud: 9600}, {FreqMHz: 436.68, UpMHz: 436.68, Mode: "Packet", Baud: 9600}}, "New in 2026", "sat_aprs", []string{"Marina_[VHF_Digi]", "Marina_[UHF_Digi]"}},

	// Voice repeaters.
	{27607, "SO-50", "fm", []Link{{FreqMHz: 436.795, UpMHz: 145.85, Mode: "FM", Note: "67 Hz tone"}}, "", "", []string{"SO-50_[FM]"}},
	{101101, "SO-131", "fm", []Link{{FreqMHz: 436.888, UpMHz: 145.925, Mode: "FM"}}, "New in 2026", "", []string{"SO-131_[V/u_FM]"}},
	{61781, "AO-123 (ASRTU-1)", "fm", []Link{{FreqMHz: 435.4, UpMHz: 145.85, Mode: "FM"}, {FreqMHz: 436.21, Mode: "SSDV images", Baud: 9600}}, "", "", []string{"AO-123_[FM]", "AO-123_[SSDV]"}},
	{43017, "AO-91", "fm", []Link{{FreqMHz: 145.96, UpMHz: 435.25, Mode: "FM"}}, "Worn battery: use in sunlight only", "", []string{"AO-91_[FM]"}},
	{43678, "PO-101", "fm", []Link{{FreqMHz: 145.9, UpMHz: 437.5, Mode: "FM"}}, "Runs on schedule only", "", []string{"PO-101_[FM]"}},
	{101102, "SO-132", "fm", []Link{{FreqMHz: 436.665, UpMHz: 29.472, Mode: "FM"}}, "New in 2026", "", []string{"SO-132_[A/u_FM]"}},
	{22825, "AO-27", "fm", []Link{{FreqMHz: 436.795, UpMHz: 145.85, Mode: "FM"}}, "Runs for a few minutes per pass", "", []string{"AO-27_[FM]"}},

	// SSB and CW transponders.
	{44909, "RS-44", "linear", []Link{{FreqMHz: 435.64, UpMHz: 145.965, Mode: "SSB / CW", Note: "435.610 to 435.670"}, {FreqMHz: 435.605, Mode: "CW beacon"}}, "", "", []string{"RS-44_[V/u]"}},
	{43803, "JO-97", "linear", []Link{{FreqMHz: 145.865, UpMHz: 435.11, Mode: "SSB / CW"}, {FreqMHz: 145.84, Mode: "Telemetry", Baud: 1200}}, "", "", []string{"JO-97_[U/v]"}},
	{39444, "AO-73 (FUNcube-1)", "linear", []Link{{FreqMHz: 145.96, UpMHz: 435.14, Mode: "SSB / CW"}, {FreqMHz: 145.935, Mode: "Telemetry", Baud: 1200}}, "", "", []string{"AO-73_[U/v]"}},
	{7530, "AO-7", "linear", []Link{{FreqMHz: 145.95, UpMHz: 432.15, Mode: "SSB / CW", Note: "mode B"}, {FreqMHz: 29.45, UpMHz: 145.9, Mode: "SSB / CW", Note: "mode A"}}, "Launched in 1974; works only in sunlight", "", []string{"AO-7_[U/v]", "AO-7_[V/a]"}},
	{24278, "FO-29", "linear", []Link{{FreqMHz: 435.85, UpMHz: 145.95, Mode: "SSB / CW"}, {FreqMHz: 435.795, Mode: "CW beacon"}}, "", "", []string{"FO-29_[V/u]"}},

	// Digital and picture satellites on 70 cm.
	{101098, "AO-129 (ERMINAZ-2U)", "data", []Link{{FreqMHz: 435.9, UpMHz: 435.9, Mode: "Packet", Baud: 9600}}, "New in 2026", "", []string{"AO-129_[U/u_Digi]"}},
	{62394, "CroCube", "data", []Link{{FreqMHz: 436.775, UpMHz: 436.775, Mode: "Packet", Baud: 9600}}, "", "", []string{"CroCube_[UHF_Digi]"}},
	{62391, "LASARsat", "data", []Link{{FreqMHz: 436.925, UpMHz: 436.925, Mode: "Packet", Baud: 9600}}, "", "", []string{"LASARsat_[UHF_Digi]"}},
	{69935, "KOSTKA", "data", []Link{{FreqMHz: 436.87, UpMHz: 436.87, Mode: "Packet", Baud: 9600}}, "", "", []string{"KOSTKA_[UHF_Digi]"}},
	{60238, "ISTSAT-1", "data", []Link{{FreqMHz: 145.895, Mode: "Telemetry", Baud: 1200}}, "Relays aircraft ADS-B from orbit", "", nil},
	{68795, "FO-126 (OrigamiSat-2)", "data", []Link{{FreqMHz: 437.505, Mode: "Telemetry", Baud: 1200}}, "New in 2026", "", nil},
	{69912, "CO-128 (MARMOTSat)", "data", []Link{{FreqMHz: 145.875, Mode: "Telemetry"}}, "New in 2026", "", []string{"CO-128_[TLM]"}},
	{57172, "RS40S (UmKA-1)", "image", []Link{{FreqMHz: 437.625, Mode: "SSTV"}}, "", "", []string{"RS40S_[SSTV]"}},
	{100470, "JAMX01", "image", []Link{{FreqMHz: 435.175, Mode: "SSTV"}, {FreqMHz: 435.5, UpMHz: 145.95, Mode: "FM repeater"}}, "New in 2026", "", []string{"JAMX01_[SSTV]"}},
	{67279, "HC1PX (Galápagos)", "image", []Link{{FreqMHz: 437.05, Mode: "SSTV"}}, "", "", []string{"HC1PX_[SSTV]"}},
}

// Gone lists satellites people still look for, with the reason they are not tracked.
type Gone struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

var NotTracked = []Gone{
	{"NOAA-15, 18, 19 (APT)", "Switched off in 2025. Meteor-M2 3 and 4 replace them for weather images."},
	{"NO-84 (PSAT)", "Burned up in the atmosphere"},
	{"NO-103 (BRICsat-2)", "Burned up in the atmosphere"},
	{"NO-104 (PSAT-2)", "Burned up in the atmosphere"},
	{"MIR-SAT1", "Burned up in the atmosphere"},
	{"AISAT-1", "Burned up in the atmosphere"},
	{"FalconSAT-3", "Burned up in the atmosphere"},
	{"IO-86 (LAPAN-A2)", "Circles the equator and never rises this far north"},
	{"PARUS-T1", "No public orbit found"},
	{"GUARANISAT-2, RIDU-Sat 1", "New on 145.825 MHz, but no public orbit yet"},
	{"QO-100", "Fixed in the sky at 25.9° E, but its downlink is 10.489 GHz and needs a dish and LNB"},
}

func find(norad int) *Sat {
	for i := range Catalog {
		if Catalog[i].NORAD == norad {
			return &Catalog[i]
		}
	}
	return nil
}
