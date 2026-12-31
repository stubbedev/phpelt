package report

import "testing"

func TestKeyOf(t *testing.T) {
	const path = "app/a:1.php"
	for _, tc := range []struct {
		of   Named
		want string
	}{
		{Named{Kind: MainKey}, "{main}@app/a:1.php"},
		{Named{Kind: FunctionKey, Name: `App\cart`}, `App\cart`},
		{Named{Kind: MethodKey, Class: `App\Cart`, Name: "total"}, `App\Cart::total`},
		{Named{Kind: MethodKey, Made: Lines{First: 3, Last: 9}, Name: "total"}, "class@anonymous@app/a:1.php:3-9::total"},
		{Named{Kind: MethodKey, Made: Lines{First: 3, Last: 9, Rank: 2}, Name: "total"}, "class@anonymous@app/a:1.php:3-9#2::total"},
		{Named{Kind: HookKey, Class: `App\Cart`, Name: "sum", Hook: "get"}, `App\Cart::$sum::get`},
		{Named{Kind: ClosureKey, At: Lines{First: 4, Last: 4}}, "{closure}@app/a:1.php:4-4"},
		{Named{Kind: ClosureKey, At: Lines{First: 4, Last: 5, Rank: 1}}, "{closure}@app/a:1.php:4-5#1"},
	} {
		key, err := KeyOf(path, tc.of)
		if err != nil {
			t.Errorf("%s: %v", tc.want, err)
			continue
		}
		if key.String() != tc.want || key.Kind() != tc.of.Kind {
			t.Errorf("%s of kind %v, want %s of kind %v", key, key.Kind(), tc.want, tc.of.Kind)
		}
	}
}
