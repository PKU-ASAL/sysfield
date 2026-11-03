package scoring

import "testing"

func TestLockedDynamicOnlyAffectsFutureSolves(t *testing.T) {
	rule := LockedDynamic{Minimum: 10, Decay: 20}
	for prior, want := range map[int]int{0: 100, 1: 80, 2: 60, 10: 10} {
		got, err := rule.Award(100, prior)
		if err != nil || got.Score != want {
			t.Fatalf("prior %d: got %#v err %v", prior, got, err)
		}
	}
}
func TestFixedIsStable(t *testing.T) {
	for i := 0; i < 3; i++ {
		got, _ := (Fixed{}).Award(100, i)
		if got.Score != 100 {
			t.Fatal(got.Score)
		}
	}
}
