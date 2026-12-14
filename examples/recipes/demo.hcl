package "demo" {
  version = "1.0"
  source {
    url    = "https://example.invalid/demo-1.0.tar.gz"
    sha256 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
  }
  dependency "host" "helper" {}
  dependency "target" "runtime" {}
  tools = { make = "4.4.1" }
  template "autotools" {
    configure_args = machine.features.tls ? ["--with-tls"] : ["--without-tls"]
  }
}

package "runtime" {
  version = "1.0"
  source {
    url    = "https://example.invalid/runtime-1.0.tar.gz"
    sha256 = "123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0"
  }
  dependency "target" "helper" {}
  template "autotools" {}
}

package "helper" {
  version = "1.0"
  source {
    url    = "https://example.invalid/helper-1.0.tar.gz"
    sha256 = "23456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef01"
  }
  env = { LC_ALL = "C" }
  template "script" {
    build   = "make"
    install = <<-EOT
      make DESTDIR="$DESTDIR" install
    EOT
  }
}
