package main

import "strings"

// Flight is one entry in the sample catalogue.
type Flight struct {
	ID             string  `json:"id"`
	Airline        string  `json:"airline"`
	FlightNumber   string  `json:"flight_number"`
	Origin         string  `json:"origin"`
	Destination    string  `json:"destination"`
	DepartsAt      string  `json:"departs_at"`
	ArrivesAt      string  `json:"arrives_at"`
	PriceUSD       float64 `json:"price_usd"`
	SeatsAvailable int     `json:"seats_available"`
}

// store is a read-only in-memory catalogue. It is never mutated after
// newStore returns, so it needs no locking.
type store struct {
	flights []Flight
	byID    map[string]Flight
}

func newStore() *store {
	flights := []Flight{
		{"FL-1001", "Maple Air", "MA 855", "YVR", "LHR", "2027-01-15T18:30:00-08:00", "2027-01-16T11:45:00Z", 742.00, 23},
		{"FL-1002", "Maple Air", "MA 116", "YVR", "YYZ", "2027-01-15T07:00:00-08:00", "2027-01-15T14:25:00-05:00", 289.50, 61},
		{"FL-1003", "Pacific Wings", "PW 7", "YVR", "NRT", "2027-01-16T13:10:00-08:00", "2027-01-17T16:20:00+09:00", 918.00, 12},
		{"FL-1004", "Deccan Jet", "DJ 502", "BLR", "DEL", "2027-01-17T06:15:00+05:30", "2027-01-17T09:00:00+05:30", 96.75, 104},
		{"FL-1005", "Deccan Jet", "DJ 188", "DEL", "LHR", "2027-01-18T02:40:00+05:30", "2027-01-18T07:05:00Z", 655.20, 37},
		{"FL-1006", "Thames Regional", "TR 31", "LHR", "CDG", "2027-01-18T09:20:00Z", "2027-01-18T11:35:00+01:00", 121.00, 48},
	}
	s := &store{flights: flights, byID: make(map[string]Flight, len(flights))}
	for _, f := range flights {
		s.byID[f.ID] = f
	}
	return s
}

// list returns the flights matching the given airport codes. An empty
// filter matches everything; matching is case-insensitive.
func (s *store) list(origin, destination string) []Flight {
	out := make([]Flight, 0, len(s.flights))
	for _, f := range s.flights {
		if origin != "" && !strings.EqualFold(f.Origin, origin) {
			continue
		}
		if destination != "" && !strings.EqualFold(f.Destination, destination) {
			continue
		}
		out = append(out, f)
	}
	return out
}

func (s *store) get(id string) (Flight, bool) {
	f, ok := s.byID[id]
	return f, ok
}
