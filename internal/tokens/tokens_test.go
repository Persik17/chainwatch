package tokens

import "testing"

func eq(t *testing.T, label string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s = %v, want %v", label, got, want)
		}
	}
}

func TestResolveSplitsByShape(t *testing.T) {
	t.Parallel()

	contracts, symbols := Resolve([]string{
		"USDT",
		"0xdAC17F958D2ee523a2206206994597C13D831ec7",
		"TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t",
		"dai",
	})

	eq(t, "contracts", contracts, []string{
		"0xdac17f958d2ee523a2206206994597c13d831ec7",
		"tr7nhqjekqxgtci8q8zy4pl8otszgjlj6t",
	})
	eq(t, "symbols", symbols, []string{"USDT", "DAI"})
}

func TestResolveNormalizesCase(t *testing.T) {
	t.Parallel()

	// Contracts are compared lowercase, symbols uppercase, so that neither
	// depends on how the user happened to type it.
	c1, s1 := Resolve([]string{"0xDAC17F958D2EE523A2206206994597C13D831EC7", "usdt"})
	c2, s2 := Resolve([]string{"0xdac17f958d2ee523a2206206994597c13d831ec7", "USDT"})

	eq(t, "contracts", c1, c2)
	eq(t, "symbols", s1, s2)
}

func TestResolveDeduplicates(t *testing.T) {
	t.Parallel()

	contracts, symbols := Resolve([]string{"USDT", "usdt", "USDt", "0xabc", "0xABC"})

	eq(t, "contracts", contracts, []string{"0xabc"})
	eq(t, "symbols", symbols, []string{"USDT"})
}

func TestResolveIgnoresBlanks(t *testing.T) {
	t.Parallel()

	contracts, symbols := Resolve([]string{"", "   ", "\t"})
	if len(contracts) != 0 || len(symbols) != 0 {
		t.Errorf("got %v and %v, want nothing", contracts, symbols)
	}
}

func TestResolveEmptyInput(t *testing.T) {
	t.Parallel()

	// No -token flag must mean every token, which downstream is an empty
	// filter rather than a filter that matches nothing.
	contracts, symbols := Resolve(nil)
	if len(contracts) != 0 || len(symbols) != 0 {
		t.Errorf("got %v and %v, want nothing", contracts, symbols)
	}
}

func TestLooksLikeContract(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   string
		want bool
	}{
		{"0xdac17f958d2ee523a2206206994597c13d831ec7", true},
		{"0XDAC17F958D2EE523A2206206994597C13D831EC7", true},
		{"TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t", true},
		{"USDT", false},
		{"Tether", false}, // starts with T but is not 34 characters
		{"TTTTTTTTTTTTTTTTTTTTTTTTTTTTTTTTTT", true}, // 34 characters, shape only
		{"", false},
	}

	for _, tc := range tests {
		if got := looksLikeContract(tc.in); got != tc.want {
			t.Errorf("looksLikeContract(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestCommonIsACopy(t *testing.T) {
	t.Parallel()

	got := Common()
	if len(got) == 0 {
		t.Fatal("Common is empty; the help text would list nothing")
	}

	got[0] = "MUTATED"
	if Common()[0] == "MUTATED" {
		t.Error("Common exposes the package slice to its callers")
	}
}
