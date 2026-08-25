package initialization

type BundleValidator struct{}

func (BundleValidator) ValidateInitializationBundle(manifest, playbook []byte, nodes []string) error {
	if _, err := ParseInitializationManifest(manifest, nodes); err != nil {
		return err
	}
	return ValidateInitializationPlaybook(playbook)
}
