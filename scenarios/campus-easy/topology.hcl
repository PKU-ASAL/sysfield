substrate "docker" {
  alias = "local"
}

resource "sysbox_network" "campus" {
  cidr = "${CYBERFIELD_INSTANCE_CIDR}"
}

resource "sysbox_image" "service" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "alpine:3.22"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_node" "service" {
	 substrate = substrate.docker.local
	 image     = sysbox_image.service.id

	 link "campus" {
	   network = sysbox_network.campus.id
	   ip      = "${CYBERFIELD_INSTANCE_IP}"
	 }
}
