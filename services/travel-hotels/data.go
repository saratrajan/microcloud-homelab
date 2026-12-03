package main

import "strings"

// Hotel is one entry in the sample catalogue.
type Hotel struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	City             string  `json:"city"`
	Country          string  `json:"country"`
	Stars            int     `json:"stars"`
	PricePerNightUSD float64 `json:"price_per_night_usd"`
	RoomsAvailable   int     `json:"rooms_available"`
}

// store is a read-only in-memory catalogue. It is never mutated after
// newStore returns, so it needs no locking.
type store struct {
	hotels []Hotel
	byID   map[string]Hotel
}

func newStore() *store {
	hotels := []Hotel{
		{"HT-2001", "Harbourfront Lodge", "Vancouver", "Canada", 4, 219.00, 14},
		{"HT-2002", "Gastown Rooms", "Vancouver", "Canada", 3, 134.50, 31},
		{"HT-2003", "Bloomsbury House", "London", "United Kingdom", 4, 268.00, 9},
		{"HT-2004", "Shinjuku Garden Inn", "Tokyo", "Japan", 3, 112.25, 42},
		{"HT-2005", "Indiranagar Residency", "Bengaluru", "India", 4, 78.00, 27},
		{"HT-2006", "Rive Gauche Suites", "Paris", "France", 5, 412.00, 5},
	}
	s := &store{hotels: hotels, byID: make(map[string]Hotel, len(hotels))}
	for _, h := range hotels {
		s.byID[h.ID] = h
	}
	return s
}

// list returns the hotels in the given city. An empty city matches
// everything; matching is case-insensitive.
func (s *store) list(city string) []Hotel {
	out := make([]Hotel, 0, len(s.hotels))
	for _, h := range s.hotels {
		if city != "" && !strings.EqualFold(h.City, city) {
			continue
		}
		out = append(out, h)
	}
	return out
}

func (s *store) get(id string) (Hotel, bool) {
	h, ok := s.byID[id]
	return h, ok
}
