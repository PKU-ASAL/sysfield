package adjustedscoring

import "testing"

func TestNetScore(t *testing.T) {
	for _, c := range []struct {
		a    int64
		b    int
		want int64
	}{{400, 1000, 360}, {600, 2000, 480}, {1, 5000, 1}, {1, 10000, 0}, {2147483647, 0, 2147483647}} {
		n, e := NetScore(c.a, c.b)
		if e != nil || n != c.want {
			t.Fatalf("%+v: %d %v", c, n, e)
		}
	}
	for _, c := range []struct {
		a int64
		b int
	}{{-1, 0}, {1, -1}, {1, 10001}, {2147483648, 0}} {
		if _, e := NetScore(c.a, c.b); e == nil {
			t.Fatal("invalid accepted", c)
		}
	}
}
