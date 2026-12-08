resource "dns_https_record_set" "www" {
  zone = "example.com."
  name = "www"
  https {
    priority = 1
    target   = "."
    params = {
      alpn     = "h2,h3"
      ipv4hint = "192.0.2.1"
      ipv6hint = "2001:db8::1"
    }
  }
  ttl = 300
}

resource "dns_https_record_set" "apex" {
  zone = "example.com."
  https {
    priority = 0
    target   = "www.example.com."
  }
  ttl = 300
}
