package providers

import "embed"

//go:embed logos/*.svg
var logos embed.FS

// Logo returns logos/<id>.svg.
func Logo(id string) ([]byte, bool) {
	b, err := logos.ReadFile("logos/" + id + ".svg")
	return b, err == nil
}
