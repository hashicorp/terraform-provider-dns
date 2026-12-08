// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/miekg/dns"

	"github.com/hashicorp/terraform-provider-dns/internal/validators/dnsvalidator"
)

var (
	_ resource.Resource                = (*dnsSVCBRecordSetResource)(nil)
	_ resource.ResourceWithImportState = (*dnsSVCBRecordSetResource)(nil)
	_ resource.ResourceWithConfigure   = (*dnsSVCBRecordSetResource)(nil)
)

func NewDnsSVCBRecordSetResource() resource.Resource {
	return &dnsSVCBRecordSetResource{rrType: dns.TypeSVCB}
}

func NewDnsHTTPSRecordSetResource() resource.Resource {
	return &dnsSVCBRecordSetResource{rrType: dns.TypeHTTPS}
}

// dnsSVCBRecordSetResource manages both SVCB and HTTPS record sets, which
// share the same RDATA format (RFC 9460).
type dnsSVCBRecordSetResource struct {
	client *DNSClient
	rrType uint16
}

func (d *dnsSVCBRecordSetResource) typeString() string {
	return dns.TypeToString[d.rrType]
}

func (d *dnsSVCBRecordSetResource) blockName() string {
	return strings.ToLower(d.typeString())
}

func (d *dnsSVCBRecordSetResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + d.blockName() + "_record_set"
}

func (d *dnsSVCBRecordSetResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	t := d.typeString()

	resp.Schema = schema.Schema{
		Description: fmt.Sprintf("Creates an %s type DNS record set (RFC 9460).", t),
		Attributes: map[string]schema.Attribute{
			"zone": schema.StringAttribute{
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					dnsvalidator.IsZoneNameValid(),
				},
				Description: "DNS zone the record set belongs to. It must be an FQDN, that is, include the trailing dot.",
			},
			"name": schema.StringAttribute{
				Optional: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					dnsvalidator.IsRecordNameValid(),
				},
				Description: "The name of the record set. The `zone` argument will be appended to this value to create " +
					"the full record path. Omit it to manage the record set at the zone apex.",
			},
			"ttl": schema.Int64Attribute{
				Optional: true,
				Computed: true,
				Default:  int64default.StaticInt64(3600),
				PlanModifiers: []planmodifier.Int64{
					int64planmodifier.RequiresReplace(),
				},
				Description: "The TTL of the record set. Defaults to `3600`.",
			},
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "Always set to the fully qualified domain name of the record set.",
			},
		},
		Blocks: map[string]schema.Block{
			d.blockName(): schema.SetNestedBlock{
				Description: fmt.Sprintf("Can be specified multiple times for each %s record.", t),
				Validators: []validator.Set{
					setvalidator.IsRequired(),
					setvalidator.SizeAtLeast(1),
				},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"priority": schema.Int64Attribute{
							Required: true,
							Description: "The priority of the record. `0` makes it an alias mode record, " +
								"any other value a service mode record.",
						},
						"target": schema.StringAttribute{
							Required: true,
							Validators: []validator.String{
								dnsvalidator.IsZoneNameValid(),
							},
							Description: "The FQDN of the target, include the trailing dot. Use `.` to point " +
								"to the owner name of the record itself.",
						},
						"params": schema.MapAttribute{
							Optional:    true,
							ElementType: types.StringType,
							Description: "The SvcParams of the record, keyed by name (`alpn`, `port`, `ipv4hint`, " +
								"`ipv6hint`, `ech`, `mandatory`, `no-default-alpn`, `keyNNNNN`...). Values use " +
								"the presentation format of RFC 9460, for example `h2,h3` for `alpn`. Keys that " +
								"take no value, like `no-default-alpn`, are set to an empty string.",
						},
					},
				},
			},
		},
	}
}

func (d *dnsSVCBRecordSetResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	client, ok := req.ProviderData.(*DNSClient)

	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *DNSClient, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)

		return
	}

	d.client = client
}

func (d *dnsSVCBRecordSetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan svcbRecordSetResourceModel

	resp.Diagnostics.Append(d.getModel(ctx, req.Plan, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	config := plan.dnsConfig()
	fqdn := resourceFQDN_framework(config)
	plan.ID = types.StringValue(fqdn)

	records, diags := d.recordsFromSet(ctx, plan.Records)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	rrs, diags := d.buildRRs(fqdn, plan.TTL.ValueInt64(), records)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	msg := new(dns.Msg)
	msg.SetUpdate(config.Zone)
	msg.Insert(rrs)

	resp.Diagnostics.Append(d.sendUpdate(msg)...)
	if resp.Diagnostics.HasError() {
		return
	}

	found, diags := d.readInto(ctx, &plan, records)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() || !found {
		return
	}

	resp.Diagnostics.Append(d.setModel(ctx, &resp.State, plan)...)
}

func (d *dnsSVCBRecordSetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state svcbRecordSetResourceModel

	resp.Diagnostics.Append(d.getModel(ctx, req.State, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	known, diags := d.recordsFromSet(ctx, state.Records)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	found, diags := d.readInto(ctx, &state, known)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !found {
		resp.State.RemoveResource(ctx)
		return
	}

	resp.Diagnostics.Append(d.setModel(ctx, &resp.State, state)...)
}

func (d *dnsSVCBRecordSetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state svcbRecordSetResourceModel

	resp.Diagnostics.Append(d.getModel(ctx, req.Plan, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(d.getModel(ctx, req.State, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	config := plan.dnsConfig()
	fqdn := resourceFQDN_framework(config)
	plan.ID = types.StringValue(fqdn)

	records, diags := d.recordsFromSet(ctx, plan.Records)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !plan.Records.Equal(state.Records) {
		rrs, diags := d.buildRRs(fqdn, plan.TTL.ValueInt64(), records)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}

		rrset, err := dns.NewRR(fmt.Sprintf("%s 0 %s", fqdn, d.typeString()))
		if err != nil {
			resp.Diagnostics.AddError("Error building DNS record:", err.Error())
			return
		}

		// RFC 2136 applies the update section in order, so the whole RRset
		// is replaced in a single atomic message.
		msg := new(dns.Msg)
		msg.SetUpdate(config.Zone)
		msg.RemoveRRset([]dns.RR{rrset})
		msg.Insert(rrs)

		resp.Diagnostics.Append(d.sendUpdate(msg)...)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	found, diags := d.readInto(ctx, &plan, records)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() || !found {
		return
	}

	resp.Diagnostics.Append(d.setModel(ctx, &resp.State, plan)...)
}

func (d *dnsSVCBRecordSetResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state svcbRecordSetResourceModel

	resp.Diagnostics.Append(d.getModel(ctx, req.State, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resourceDnsDelete_framework(state.dnsConfig(), d.client, d.rrType)...)
}

func (d *dnsSVCBRecordSetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	config, diags := resourceDnsImport_framework(req.ID, d.client)
	resp.Diagnostics.Append(diags...)
	if diags.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	if config.Name != "" {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), config.Name)...)
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("zone"), config.Zone)...)
}

type attributeGetter interface {
	GetAttribute(ctx context.Context, p path.Path, target interface{}) diag.Diagnostics
}

// The record block is named after the record type, so the model can't be
// read or written with a single tfsdk struct tag.
func (d *dnsSVCBRecordSetResource) getModel(ctx context.Context, src attributeGetter, m *svcbRecordSetResourceModel) diag.Diagnostics {
	var diags diag.Diagnostics

	diags.Append(src.GetAttribute(ctx, path.Root("id"), &m.ID)...)
	diags.Append(src.GetAttribute(ctx, path.Root("zone"), &m.Zone)...)
	diags.Append(src.GetAttribute(ctx, path.Root("name"), &m.Name)...)
	diags.Append(src.GetAttribute(ctx, path.Root("ttl"), &m.TTL)...)
	diags.Append(src.GetAttribute(ctx, path.Root(d.blockName()), &m.Records)...)

	return diags
}

func (d *dnsSVCBRecordSetResource) setModel(ctx context.Context, dst *tfsdk.State, m svcbRecordSetResourceModel) diag.Diagnostics {
	var diags diag.Diagnostics

	diags.Append(dst.SetAttribute(ctx, path.Root("id"), m.ID)...)
	diags.Append(dst.SetAttribute(ctx, path.Root("zone"), m.Zone)...)
	diags.Append(dst.SetAttribute(ctx, path.Root("name"), m.Name)...)
	diags.Append(dst.SetAttribute(ctx, path.Root("ttl"), m.TTL)...)
	diags.Append(dst.SetAttribute(ctx, path.Root(d.blockName()), m.Records)...)

	return diags
}

func (d *dnsSVCBRecordSetResource) sendUpdate(msg *dns.Msg) diag.Diagnostics {
	var diags diag.Diagnostics

	r, err := exchange(msg, true, d.client)
	if err != nil {
		diags.AddError("Error updating DNS record:", err.Error())
		return diags
	}
	if r.Rcode != dns.RcodeSuccess {
		diags.AddError(fmt.Sprintf("Error updating DNS record: %v", r.Rcode), dns.RcodeToString[r.Rcode])
	}

	return diags
}

// readInto queries the record set and stores it in model. Records that are
// semantically equal to one in known keep their configured representation,
// so that values the server normalizes (IPv6 hints, key order...) don't show
// up as a diff.
func (d *dnsSVCBRecordSetResource) readInto(ctx context.Context, model *svcbRecordSetResourceModel, known []svcbBlockConfig) (bool, diag.Diagnostics) {
	var diags diag.Diagnostics

	config := model.dnsConfig()
	fqdn := resourceFQDN_framework(config)

	answers, readDiags := resourceDnsRead_framework(config, d.client, d.rrType)
	diags.Append(readDiags...)
	if diags.HasError() || len(answers) == 0 {
		return false, diags
	}

	var knownRRs []dns.RR
	for _, k := range known {
		rr, err := d.buildRR(fqdn, 0, k)
		if err != nil {
			knownRRs = append(knownRRs, nil)
			continue
		}
		knownRRs = append(knownRRs, rr)
	}

	var ttl sort.IntSlice
	var records []svcbBlockConfig

	for _, answer := range answers {
		svcb, ok := svcbFromRR(answer, d.rrType)
		if !ok {
			diags.AddError("Error querying DNS record:", fmt.Sprintf("didn't get an %s record", d.typeString()))
			return false, diags
		}
		ttl = append(ttl, int(svcb.Hdr.Ttl))

		matched := false
		for i, k := range knownRRs {
			if k != nil && dns.IsDuplicate(k, answer) {
				records = append(records, known[i])
				matched = true
				break
			}
		}
		if matched {
			continue
		}

		record, convDiags := svcbBlockFromRR(svcb)
		diags.Append(convDiags...)
		if diags.HasError() {
			return false, diags
		}
		records = append(records, record)
	}
	sort.Sort(ttl)

	set, convDiags := types.SetValueFrom(ctx, svcbBlockObjectType, records)
	diags.Append(convDiags...)
	if diags.HasError() {
		return false, diags
	}

	model.Records = set
	model.TTL = types.Int64Value(int64(ttl[0]))
	model.ID = types.StringValue(fqdn)

	return true, diags
}

func (d *dnsSVCBRecordSetResource) recordsFromSet(ctx context.Context, set types.Set) ([]svcbBlockConfig, diag.Diagnostics) {
	var records []svcbBlockConfig

	if set.IsNull() || set.IsUnknown() {
		return records, nil
	}

	diags := set.ElementsAs(ctx, &records, false)

	return records, diags
}

func (d *dnsSVCBRecordSetResource) buildRRs(fqdn string, ttl int64, records []svcbBlockConfig) ([]dns.RR, diag.Diagnostics) {
	var diags diag.Diagnostics
	var rrs []dns.RR

	for _, record := range records {
		rr, err := d.buildRR(fqdn, ttl, record)
		if err != nil {
			diags.AddError(fmt.Sprintf("Error building %s record:", d.typeString()), err.Error())
			return nil, diags
		}
		rrs = append(rrs, rr)
	}

	return rrs, diags
}

func (d *dnsSVCBRecordSetResource) buildRR(fqdn string, ttl int64, record svcbBlockConfig) (dns.RR, error) {
	var b strings.Builder

	fmt.Fprintf(&b, "%s %d %s %d %s", fqdn, ttl, d.typeString(), record.Priority.ValueInt64(), record.Target.ValueString())

	params := make(map[string]string, len(record.Params.Elements()))
	for k, v := range record.Params.Elements() {
		s, ok := v.(types.String)
		if !ok || s.IsNull() || s.IsUnknown() {
			return nil, fmt.Errorf("value of SvcParam %q is not a known string", k)
		}
		params[k] = s.ValueString()
	}

	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		b.WriteString(" ")
		b.WriteString(k)
		if v := params[k]; v != "" {
			b.WriteString(`="`)
			b.WriteString(strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v))
			b.WriteString(`"`)
		}
	}

	return dns.NewRR(b.String())
}

func svcbFromRR(rr dns.RR, rrType uint16) (*dns.SVCB, bool) {
	switch r := rr.(type) {
	case *dns.SVCB:
		return r, rrType == dns.TypeSVCB
	case *dns.HTTPS:
		return &r.SVCB, rrType == dns.TypeHTTPS
	default:
		return nil, false
	}
}

func svcbBlockFromRR(rr *dns.SVCB) (svcbBlockConfig, diag.Diagnostics) {
	params := make(map[string]attr.Value, len(rr.Value))
	for _, kv := range rr.Value {
		params[kv.Key().String()] = types.StringValue(kv.String())
	}

	record := svcbBlockConfig{
		Priority: types.Int64Value(int64(rr.Priority)),
		Target:   types.StringValue(rr.Target),
		Params:   types.MapNull(types.StringType),
	}

	if len(params) == 0 {
		return record, nil
	}

	m, diags := types.MapValue(types.StringType, params)
	record.Params = m

	return record, diags
}

var svcbBlockObjectType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"priority": types.Int64Type,
		"target":   types.StringType,
		"params":   types.MapType{ElemType: types.StringType},
	},
}

type svcbRecordSetResourceModel struct {
	ID      types.String
	Zone    types.String
	Name    types.String
	Records types.Set
	TTL     types.Int64
}

type svcbBlockConfig struct {
	Priority types.Int64  `tfsdk:"priority"`
	Target   types.String `tfsdk:"target"`
	Params   types.Map    `tfsdk:"params"`
}

func (m svcbRecordSetResourceModel) dnsConfig() dnsConfig {
	return dnsConfig{
		Name: m.Name.ValueString(),
		Zone: m.Zone.ValueString(),
	}
}
