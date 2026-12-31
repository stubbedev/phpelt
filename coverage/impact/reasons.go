package impact

import "slices"

// Reasons tells why every test has to run, where that is so.
func (s *Selection) Reasons() []string {
	why := slices.Clone(s.Why)
	for _, f := range s.Files {
		if f.Effect == Every {
			why = append(why, f.Path+": "+f.Why)
		}
	}
	return why
}
