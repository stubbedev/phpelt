package convert

import "testing"

func TestReadBy(t *testing.T) {
	for release, want := range map[string]string{
		"12.5.12": "php-12", "13.0.0": "php-12", "14.0.0": "", "14.3.4": "", "14.3.5": "php-14.5", "14.5.2": "php-14.5",
		"14.6.4": "php-14.6", "14.7.0": "php", "14.12.1": "php", "11.0.1": "", "15.0.0": "", "dev": "",
	} {
		format, err := ReadBy(release)
		if (err == nil) != (want != "") || err == nil && format.String() != want {
			t.Errorf("%s: %s, %v, want %q", release, format, err, want)
		}
	}
}
