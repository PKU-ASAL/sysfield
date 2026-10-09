package canary

import (
	"encoding/hex"
	"errors"
)

// GenerationV1 is the new model's sole derivation protocol. This type does not
// select an old implementation or admit historical flags for scoring.
const GenerationV1 = "generation-v1"

var ErrInvalidInstance = errors.New("canary: invalid flag instance")

// Instance stores the digest of one objective in one runtime generation.
// It contains no plaintext or mutable active flag. The authoritative current
// generation is read from the assignment inside the submission transaction.
type Instance struct {
	AssignmentID      string
	Generation        int
	ObjectiveKey      string
	DerivationVersion string
	Digest            Digest
}

func (i Instance) Validate() error {
	if i.AssignmentID == "" || i.ObjectiveKey == "" || i.Generation < 0 || i.DerivationVersion != GenerationV1 || len(i.Digest) != sha256HexLength {
		return ErrInvalidInstance
	}
	if raw, err := hex.DecodeString(string(i.Digest)); err != nil || hex.EncodeToString(raw) != string(i.Digest) {
		return ErrInvalidInstance
	}
	return nil
}

const sha256HexLength = 64

// IsCurrent checks instance identity only, not caller authorization, competition
// time or the submitted value. Those checks remain required before awarding.
func (i Instance) IsCurrent(assignmentID string, generation int, objectiveKey string) bool {
	return i.Validate() == nil && i.AssignmentID == assignmentID && i.Generation == generation && i.ObjectiveKey == objectiveKey
}
