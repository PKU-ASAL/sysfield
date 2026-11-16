package adjustedscoring

import "errors"

var ErrInvalid = errors.New("invalid adjusted score")

func NetScore(award int64, bps int) (int64, error) {
	if award < 0 || award > 2147483647 || bps < 0 || bps > 10000 {
		return 0, ErrInvalid
	}
	return (award*int64(10000-bps) + 5000) / 10000, nil
}
