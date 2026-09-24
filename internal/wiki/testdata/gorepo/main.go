package main

import (
	"fmt"

	"example.com/demo/internal/store"
)

// Build returns a populated store.
func Build(values []string) *store.Store {
	s := store.New()
	for _, value := range values {
		s.Add(value)
	}
	return s
}

func main() {
	fmt.Println(Build([]string{"a"}).Len())
}
