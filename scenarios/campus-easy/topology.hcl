substrate "docker" {
  alias = "local"
}

resource "sysbox_network" "campus" {
  # Addressing scheme: revision-offset-v1.
  cidr = "${CYBERFIELD_INSTANCE_CIDR}"
  nat  = true
}

resource "sysbox_image" "web" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/library/python@sha256:db3ff2e1800a8581e2c48a27c3995339d47bdf046da21c7627accd3d51053a93"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_image" "dnsmasq" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "docker.1ms.run/andyshinn/dnsmasq@sha256:4fea93e30551a5971e8934c4b47f70d293c2774a9c7dae1edb1a663e2b2402a3"
  architecture = "amd64"
  guest_family = "linux"
}

resource "sysbox_node" "web" {
  substrate = substrate.docker.local
  image     = sysbox_image.web.id

  link "campus" {
    network = sysbox_network.campus.id
    ip      = "${CYBERFIELD_INSTANCE_IP}"
    aliases = ["portal.campus.test"]
  }

  provider "docker" {
    entrypoint = ["python3"]
    command    = ["-m", "http.server", "80", "--directory", "/srv/www"]
  }
}

resource "sysbox_node" "dns" {
  substrate = substrate.docker.local
  image     = sysbox_image.dnsmasq.id

  link "campus" {
    network = sysbox_network.campus.id
    ip      = "${CYBERFIELD_INSTANCE_IP_20}"
    aliases = ["dns.campus.test"]
  }

  provider "docker" {
    command = ["--log-facility=-"]
  }
}
