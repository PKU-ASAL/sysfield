package canary

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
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

// DeriveInstances is shared by initial creation and every generation transition.
// It validates objective uniqueness and fingerprints exactly the derived flags.
func DeriveInstances(key []byte, assignmentID string, generation int, objectives []string) ([]Instance, string, error) {
	if assignmentID == "" || generation < 0 || (len(objectives) > 0 && len(key) == 0) {
		return nil, "", ErrInvalidInstance
	}
	if len(objectives) == 0 {
		return nil, "", nil
	}
	names := append([]string(nil), objectives...)
	slices.Sort(names)
	instances := make([]Instance, 0, len(names))
	fingerprint := sha256.New()
	for index, name := range names {
		if name == "" || (index > 0 && names[index-1] == name) {
			return nil, "", ErrInvalidInstance
		}
		value := DeriveValue(key, assignmentID, generation, name)
		instances = append(instances, Instance{AssignmentID: assignmentID, Generation: generation, ObjectiveKey: name, DerivationVersion: GenerationV1, Digest: ComputeDigest(key, value)})
		fingerprint.Write([]byte(name))
		fingerprint.Write([]byte{0})
		fingerprint.Write([]byte(value))
		fingerprint.Write([]byte{0})
	}
	return instances, hex.EncodeToString(fingerprint.Sum(nil)), nil
}
