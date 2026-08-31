package scenario

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTopologyReferencesLocalImagesDetectsRootfs(t *testing.T) {
	raw := []byte(`
resource "sysbox_image" "microvm" {
  kind   = "rootfs"
  source = "/var/cache/sysbox/rootfs.ext4"
}
`)
	require.True(t, TopologyReferencesLocalImages(raw))
}

func TestTopologyReferencesLocalImagesDetectsQcow2(t *testing.T) {
	raw := []byte(`
resource "sysbox_image" "vm" {
  kind   = "qcow2"
  source = "/var/cache/sysbox/image.qcow2"
}
`)
	require.True(t, TopologyReferencesLocalImages(raw))
}

func TestTopologyReferencesLocalImagesAllowsPureOCI(t *testing.T) {
	raw := []byte(`
resource "sysbox_image" "python" {
  kind   = "oci"
  source = "docker.1ms.run/library/python:3.13-bookworm"
}
`)
	require.False(t, TopologyReferencesLocalImages(raw))
}

func TestTopologyReferencesLocalImagesIgnoresUnparsableInput(t *testing.T) {
	require.False(t, TopologyReferencesLocalImages([]byte("{{{ not hcl")))
}
