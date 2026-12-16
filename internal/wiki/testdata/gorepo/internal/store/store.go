package store

// Store keeps values in insertion order.
type Store struct {
	values []string
}

// New returns an empty Store.
func New() *Store {
	return &Store{}
}

// Add appends a value.
func (s *Store) Add(value string) {
	s.values = append(s.values, value)
}

// Len reports how many values are held.
func (s *Store) Len() int {
	return len(s.values)
}

// All returns every value.
func (s *Store) All() []string {
	return s.values
}

func normalize(value string) string {
	return value
}
