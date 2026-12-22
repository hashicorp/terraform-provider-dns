resource "dns_svcb_record_set" "doh" {
  zone = "example.com."
  name = "_dns.ns"
  svcb {
    priority = 1
    target   = "ns.example.com."
    params = {
      alpn    = "h2"
      dohpath = "/dns-query{?dns}"
    }
  }
  ttl = 300
}
