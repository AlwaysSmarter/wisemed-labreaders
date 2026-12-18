package cashregister

import "fmt"

// ModelProfile separates catalogue/name limits from printed line width.
// A text profile alone does not establish wire-protocol compatibility.
type ModelProfile struct {
	ID               string `json:"id"`
	Label            string `json:"label"`
	NameCharacters   int    `json:"name_characters"`
	NameBytes        int    `json:"name_bytes"`
	PrintColumns     int    `json:"print_columns,omitempty"`
	ReceiptSupported bool   `json:"receipt_supported"`
	Source           string `json:"source,omitempty"`
}

func modelProfiles() []ModelProfile {
	return []ModelProfile{
		{"daisy-compact-m-ro", "Daisy Compact M · România", 30, 30, 32, true, "https://daisy-tech.ro/case-de-marcat/daisy-compact-m/"},
		{"", "Profil RO existent · model nespecificat", 72, 72, 0, true, ""},
		{"dp25-ro-2018", "Datecs DP25 · România, generația 2018", 72, 72, 42, true, "https://www.datecs.ro/casa-de-marcat-datecs-dp25.html"},
		{"dp50-ro-legacy", "Datecs DP50 · România, generația veche (protocol neimplementat)", 22, 22, 0, false, "https://www.datecs.ro/casa-de-marcat-dp50.html"},
	}
}
func modelProfile(id string) (ModelProfile, error) {
	for _, p := range modelProfiles() {
		if p.ID == id {
			return p, nil
		}
	}
	return ModelProfile{}, fmt.Errorf("unknown cash register model %q", id)
}
