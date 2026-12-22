// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/miekg/dns"
)

func TestAccDnsHTTPSRecordSet_Basic(t *testing.T) {
	resourceName := "dns_https_record_set.foo"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV5ProviderFactories: testProtoV5ProviderFactories,
		CheckDestroy:             testAccCheckDnsHTTPSRecordSetDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDnsHTTPSRecordSet_basic,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "id", "www.example.com."),
					resource.TestCheckResourceAttr(resourceName, "https.#", "1"),
					resource.TestCheckTypeSetElemNestedAttrs(resourceName, "https.*", map[string]string{
						"priority":        "1",
						"target":          ".",
						"params.%":        "3",
						"params.alpn":     "h2,h3",
						"params.port":     "443",
						"params.ipv4hint": "192.0.2.1,192.0.2.2",
					}),
				),
			},
			{
				Config: testAccDnsHTTPSRecordSet_update,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "https.#", "2"),
					resource.TestCheckTypeSetElemNestedAttrs(resourceName, "https.*", map[string]string{
						"priority":        "1",
						"target":          ".",
						"params.%":        "3",
						"params.alpn":     "h2,h3",
						"params.port":     "8443",
						"params.ipv4hint": "192.0.2.1,192.0.2.2",
					}),
					resource.TestCheckTypeSetElemNestedAttrs(resourceName, "https.*", map[string]string{
						"priority":               "2",
						"target":                 "backup.example.com.",
						"params.%":               "2",
						"params.alpn":            "h2",
						"params.no-default-alpn": "",
					}),
				),
			},
			{
				PreConfig: func() { testRemoveRecord(t, "HTTPS", "www") },
				Config:    testAccDnsHTTPSRecordSet_update,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "https.#", "2"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccDnsHTTPSRecordSet_Apex(t *testing.T) {
	resourceName := "dns_https_record_set.apex"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV5ProviderFactories: testProtoV5ProviderFactories,
		CheckDestroy:             testAccCheckDnsHTTPSRecordSetDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDnsHTTPSRecordSet_apex,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "id", "example.com."),
					resource.TestCheckResourceAttr(resourceName, "https.#", "1"),
					resource.TestCheckTypeSetElemNestedAttrs(resourceName, "https.*", map[string]string{
						"priority": "0",
						"target":   "www.example.com.",
					}),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateId:     "example.com.",
				ImportStateVerify: true,
			},
		},
	})
}

// The server returns some SvcParams in a canonical form (lowercase IPv6,
// sorted mandatory keys). That must not show up as a diff.
func TestAccDnsHTTPSRecordSet_Normalized(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV5ProviderFactories: testProtoV5ProviderFactories,
		CheckDestroy:             testAccCheckDnsHTTPSRecordSetDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDnsHTTPSRecordSet_normalized,
			},
			{
				Config: testAccDnsHTTPSRecordSet_normalized,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
		},
	})
}

func TestAccDnsSVCBRecordSet_Basic(t *testing.T) {
	resourceName := "dns_svcb_record_set.foo"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV5ProviderFactories: testProtoV5ProviderFactories,
		CheckDestroy:             testAccCheckDnsSVCBRecordSetDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDnsSVCBRecordSet_basic,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "id", "_dns.ns.example.com."),
					resource.TestCheckResourceAttr(resourceName, "svcb.#", "1"),
					resource.TestCheckTypeSetElemNestedAttrs(resourceName, "svcb.*", map[string]string{
						"priority":       "1",
						"target":         "ns.example.com.",
						"params.%":       "2",
						"params.alpn":    "h2",
						"params.dohpath": "/dns-query{?dns}",
					}),
				),
			},
			{
				Config: testAccDnsSVCBRecordSet_update,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "svcb.#", "2"),
					resource.TestCheckTypeSetElemNestedAttrs(resourceName, "svcb.*", map[string]string{
						"priority":        "2",
						"target":          "ns.example.com.",
						"params.%":        "3",
						"params.alpn":     "dot",
						"params.port":     "853",
						"params.key65000": "opaque",
					}),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func testAccCheckDnsHTTPSRecordSetDestroy(s *terraform.State) error {
	return testAccCheckDnsDestroy(s, "dns_https_record_set", dns.TypeHTTPS)
}

func testAccCheckDnsSVCBRecordSetDestroy(s *terraform.State) error {
	return testAccCheckDnsDestroy(s, "dns_svcb_record_set", dns.TypeSVCB)
}

var testAccDnsHTTPSRecordSet_basic = `
  resource "dns_https_record_set" "foo" {
    zone = "example.com."
    name = "www"
    https {
      priority = 1
      target   = "."
      params = {
        alpn     = "h2,h3"
        port     = "443"
        ipv4hint = "192.0.2.1,192.0.2.2"
      }
    }
    ttl = 300
  }`

var testAccDnsHTTPSRecordSet_update = `
  resource "dns_https_record_set" "foo" {
    zone = "example.com."
    name = "www"
    https {
      priority = 1
      target   = "."
      params = {
        alpn     = "h2,h3"
        port     = "8443"
        ipv4hint = "192.0.2.1,192.0.2.2"
      }
    }
    https {
      priority = 2
      target   = "backup.example.com."
      params = {
        alpn              = "h2"
        "no-default-alpn" = ""
      }
    }
    ttl = 300
  }`

var testAccDnsHTTPSRecordSet_apex = `
  resource "dns_https_record_set" "apex" {
    zone = "example.com."
    https {
      priority = 0
      target   = "www.example.com."
    }
    ttl = 300
  }`

var testAccDnsHTTPSRecordSet_normalized = `
  resource "dns_https_record_set" "foo" {
    zone = "example.com."
    name = "norm"
    https {
      priority = 1
      target   = "."
      params = {
        mandatory = "ipv6hint,alpn"
        alpn      = "h2"
        ipv6hint  = "2001:DB8:0:0:0:0:0:1"
      }
    }
    ttl = 300
  }`

var testAccDnsSVCBRecordSet_basic = `
  resource "dns_svcb_record_set" "foo" {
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
  }`

var testAccDnsSVCBRecordSet_update = `
  resource "dns_svcb_record_set" "foo" {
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
    svcb {
      priority = 2
      target   = "ns.example.com."
      params = {
        alpn     = "dot"
        port     = "853"
        key65000 = "opaque"
      }
    }
    ttl = 300
  }`
