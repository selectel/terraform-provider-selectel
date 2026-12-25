package selectel

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
	privatedns "github.com/selectel/private-dns-go/pkg/v1"
)

const (
	minRecordValues = 1
	maxRecordValues = 100
	// unsetRecordTTL is how the service stores a record without its own TTL: the zone TTL applies to it.
	unsetRecordTTL = -1
	defaultZoneTTL = 3600
)

func resourcePrivateDNSZoneV1() *schema.Resource {
	return &schema.Resource{
		CreateContext: resourcePrivateDNSZoneV1Create,
		ReadContext:   resourcePrivateDNSZoneV1Read,
		DeleteContext: resourcePrivateDNSZoneV1Delete,
		UpdateContext: resourcePrivateDNSZoneV1Update,
		Importer: &schema.ResourceImporter{
			StateContext: resourcePrivateDNSZoneV1ImportState,
		},
		SchemaVersion: 1,
		StateUpgraders: []schema.StateUpgrader{
			{
				Version: 0,
				Type:    privateDNSZoneV1StateTypeV0(),
				Upgrade: upgradePrivateDNSZoneV1StateV0,
			},
		},
		Schema: map[string]*schema.Schema{
			"region": {
				Type:     schema.TypeString,
				Required: true,
				ForceNew: true,
			},
			"project_id": {
				Type:     schema.TypeString,
				Required: true,
				ForceNew: true,
			},
			"domain": {
				Type:     schema.TypeString,
				Required: true,
				ForceNew: true,
			},
			"ttl": {
				Type:     schema.TypeInt,
				Optional: true,
				Default:  defaultZoneTTL,
			},
			"serial_number": {
				Type:     schema.TypeInt,
				Computed: true,
			},
			"records": {
				Type:     schema.TypeList,
				Optional: true,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"domain": {
							Type:     schema.TypeString,
							Required: true,
						},
						"type": {
							Type:     schema.TypeString,
							Required: true,
							ValidateFunc: validation.StringInSlice([]string{
								TypeRecordA,
								TypeRecordAAAA,
								TypeRecordTXT,
								TypeRecordCNAME,
								TypeRecordMX,
							}, false),
						},
						"ttl": {
							Type:     schema.TypeInt,
							Optional: true,
							Default:  unsetRecordTTL,
						},
						"values": {
							Type:     schema.TypeList,
							Required: true,
							MinItems: minRecordValues,
							MaxItems: maxRecordValues,
							Elem:     &schema.Schema{Type: schema.TypeString},
						},
					},
				},
			},
			"bindings": {
				Type:     schema.TypeList,
				Computed: true,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"resource_id": {
							Type:     schema.TypeString,
							Computed: true,
						},
						"resource_type": {
							Type:     schema.TypeString,
							Computed: true,
						},
					},
				},
			},
		},
	}
}

func resourcePrivateDNSZoneV1Create(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	client, diagErr := getPrivateDNSClient(d, meta)
	if diagErr != nil {
		return diagErr
	}

	opts := &privatedns.ZoneCreateDTO{
		Name:   d.Get("domain").(string),
		Domain: d.Get("domain").(string),
	}
	if ttlVal := d.Get("ttl"); ttlVal != nil {
		ttl := ttlVal.(int)
		opts.TTL = &ttl
	}

	recordsFields := d.Get("records")
	if recordsFields != nil {
		records := recordsFields.([]any)
		opts.Records = make([]*privatedns.RecordSetDTO, 0, len(records))
		for _, rec := range records {
			opts.Records = append(opts.Records, objectMapToAddPrivateDNSRecord(rec.(map[string]any)))
		}
	}

	log.Print(msgCreate(objectPrivateDNSZone, opts))

	zone, err := client.CreateZone(ctx, opts)
	if err != nil {
		return diag.FromErr(errCreatingObject(objectPrivateDNSZone, err))
	}

	d.SetId(zone.ID)
	fillPrivateDNSZoneV1Data(zone, d)

	return nil
}

func resourcePrivateDNSZoneV1Read(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	client, diagErr := getPrivateDNSClient(d, meta)
	if diagErr != nil {
		return diagErr
	}

	log.Print(msgGet(objectPrivateDNSZone, d.Id()))

	zone, err := client.GetZone(ctx, d.Id())
	if err != nil {
		return diag.FromErr(errGettingObject(objectPrivateDNSZone, d.Id(), err))
	}

	fillPrivateDNSZoneV1Data(zone, d)

	return nil
}

func resourcePrivateDNSZoneV1Update(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	client, diagErr := getPrivateDNSClient(d, meta)
	if diagErr != nil {
		return diagErr
	}

	opts := privatedns.ZoneUpdateDto{}
	if d.HasChange("ttl") {
		ttlVal := d.Get("ttl")
		if ttlVal != nil {
			ttl := ttlVal.(int)
			opts.TTL = &ttl
		}

		err := client.UpdateZone(ctx, d.Id(), &opts)
		if err != nil {
			return diag.FromErr(errUpdatingObject(objectPrivateDNSZone, d.Id(), err))
		}
	}

	if d.HasChange("records") {
		recordChanges := processPrivateDNSRecordChanges(d)
		_, err := client.PutRecords(ctx, d.Id(), recordChanges)
		if err != nil {
			return diag.FromErr(errUpdatingObject(objectPrivateDNSZone, d.Id(), err))
		}
	}

	return resourcePrivateDNSZoneV1Read(ctx, d, meta)
}

func resourcePrivateDNSZoneV1Delete(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	client, diagErr := getPrivateDNSClient(d, meta)
	if diagErr != nil {
		return diagErr
	}
	log.Print(msgDelete(objectPrivateDNSService, d.Id()))
	err := client.DeleteZone(ctx, d.Id())
	if err != nil {
		return diag.FromErr(errGettingObject(objectPrivateDNSZone, d.Id(), err))
	}

	return nil
}

func resourcePrivateDNSZoneV1ImportState(_ context.Context, d *schema.ResourceData, meta any) ([]*schema.ResourceData, error) {
	config := meta.(*Config)
	if config.ProjectID == "" {
		return nil, fmt.Errorf("INFRA_PROJECT_ID must be set for the resource import")
	}

	if config.Region == "" {
		return nil, fmt.Errorf("INFRA_REGION must be set for the resource import")
	}

	d.Set("project_id", config.ProjectID)
	d.Set("region", config.Region)

	return []*schema.ResourceData{d}, nil
}

func privateDNSRecordKey(v any) string {
	m := v.(map[string]any)
	return buildPrivateDNSRecordKey(m["type"].(string), m["domain"].(string))
}

func buildPrivateDNSRecordKey(recType, domain string) string {
	return recType + " " + domain
}

func orderPrivateDNSRecordsLike(records []*privatedns.Record, prior []any) []*privatedns.Record {
	position := make(map[string]int, len(prior))
	for i, rec := range prior {
		position[privateDNSRecordKey(rec)] = i
	}

	ordered := slices.Clone(records)
	slices.SortFunc(ordered, func(a, b *privatedns.Record) int {
		posA, okA := position[buildPrivateDNSRecordKey(a.Type, a.Domain)]
		posB, okB := position[buildPrivateDNSRecordKey(b.Type, b.Domain)]
		switch {
		case okA && okB:
			return posA - posB
		case okA:
			return -1
		case okB:
			return 1
		}

		return cmp.Or(strings.Compare(a.Type, b.Type), strings.Compare(a.Domain, b.Domain))
	})

	return ordered
}

// filterManualPrivateDNSRecords drops the records created by the service itself: they are marked
// as generated and have no TTL. A record from the configuration can look the same, because the service
// also marks it, permanently, once a network port gets the same name. So the records that are already
// in prior are kept.
func filterManualPrivateDNSRecords(records []*privatedns.Record, prior []any) []*privatedns.Record {
	known := make(map[string]struct{}, len(prior))
	for _, rec := range prior {
		known[privateDNSRecordKey(rec)] = struct{}{}
	}

	manual := make([]*privatedns.Record, 0, len(records))
	for _, record := range records {
		if record == nil {
			continue
		}
		_, isKnown := known[buildPrivateDNSRecordKey(record.Type, record.Domain)]
		if record.Generated && record.TTL == unsetRecordTTL && !isKnown {
			continue
		}
		manual = append(manual, record)
	}

	return manual
}

func fillPrivateDNSZoneV1Data(zone *privatedns.ZoneDetails, d *schema.ResourceData) {
	d.Set("domain", zone.Domain)
	d.Set("serial_number", zone.SerialNumber)
	d.Set("ttl", zone.TTL)

	bindings := make([]any, 0, len(zone.Bindings))
	for _, binding := range zone.Bindings {
		bindings = append(bindings, map[string]any{
			"resource_id":   binding.ResourceID,
			"resource_type": binding.ResourceType,
		})
	}
	d.Set("bindings", bindings)

	priorRecords, _ := d.Get("records").([]any)
	manualRecords := filterManualPrivateDNSRecords(zone.Records, priorRecords)
	ordered := orderPrivateDNSRecordsLike(manualRecords, priorRecords)

	records := make([]any, 0, len(ordered))
	for _, record := range ordered {
		records = append(records, map[string]any{
			"domain": record.Domain,
			"type":   record.Type,
			"ttl":    record.TTL,
			"values": record.Values,
		})
	}
	d.Set("records", records)
}

func processPrivateDNSRecordChanges(d *schema.ResourceData) *privatedns.PutRecordsDTO {
	oldVal, newVal := d.GetChange("records")
	oldRecords := oldVal.([]any)
	newRecords := newVal.([]any)

	existed := map[string]map[string]any{}
	for _, rec := range oldRecords {
		recObject := rec.(map[string]any)
		existed[privateDNSRecordKey(recObject)] = recObject
	}

	dto := &privatedns.PutRecordsDTO{
		Set: make([]*privatedns.RecordSetDTO, 0),
	}

	for _, rec := range newRecords {
		recObject := rec.(map[string]any)
		dto.Set = append(dto.Set, objectMapToAddPrivateDNSRecord(recObject))
		delete(existed, privateDNSRecordKey(rec))
	}

	if len(existed) > 0 {
		dto.Delete = make([]*privatedns.RecordDeleteDTO, 0, len(existed))
		for _, rec := range existed {
			dto.Delete = append(dto.Delete, &privatedns.RecordDeleteDTO{
				Type:   rec["type"].(string),
				Domain: rec["domain"].(string),
			})
		}
	}

	return dto
}

func objectMapToAddPrivateDNSRecord(recMap map[string]any) *privatedns.RecordSetDTO {
	record := &privatedns.RecordSetDTO{
		Type:   recMap["type"].(string),
		Domain: recMap["domain"].(string),
	}

	ttlField := recMap["ttl"]
	if ttlField != nil {
		ttl := ttlField.(int)
		record.TTL = &ttl
	}

	valuesField := recMap["values"].([]any)
	record.Values = make([]string, 0, len(valuesField))
	for _, value := range valuesField {
		record.Values = append(record.Values, value.(string))
	}

	return record
}

// privateDNSZoneV1StateTypeV0 is the state type of schema version 0. Do not change it along with the schema.
func privateDNSZoneV1StateTypeV0() cty.Type {
	return cty.Object(map[string]cty.Type{
		"id":            cty.String,
		"region":        cty.String,
		"project_id":    cty.String,
		"domain":        cty.String,
		"ttl":           cty.Number,
		"serial_number": cty.Number,
		"records": cty.List(cty.Object(map[string]cty.Type{
			"domain": cty.String,
			"type":   cty.String,
			"ttl":    cty.Number,
			"values": cty.List(cty.String),
		})),
		"bindings": cty.List(cty.Object(map[string]cty.Type{
			"resource_id":   cty.String,
			"resource_type": cty.String,
		})),
	})
}

// upgradePrivateDNSZoneV1StateV0 removes the records without a TTL from the state. The provider used to save
// all the records of the zone, including the ones created by the service, but it always sent a TTL
// for the records from the configuration. Since version 1 these records can also have no TTL,
// so this is the last moment when the two can be told apart.
func upgradePrivateDNSZoneV1StateV0(_ context.Context, rawState map[string]any, _ any) (map[string]any, error) {
	records, ok := rawState["records"].([]any)
	if !ok {
		return rawState, nil
	}

	rawState["records"] = slices.DeleteFunc(records, func(rec any) bool {
		record, ok := rec.(map[string]any)

		// Numbers in the raw state are decoded from JSON as float64.
		return ok && record["ttl"] == float64(unsetRecordTTL)
	})

	return rawState, nil
}
