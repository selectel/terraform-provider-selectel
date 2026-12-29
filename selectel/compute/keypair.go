package compute

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	sdk "github.com/selectel/compute-go/pkg/v1"
	"github.com/selectel/compute-go/pkg/v1/keypair"
	"github.com/terraform-providers/terraform-provider-selectel/selectel/internal/schemadoc"
)

const (
	keyPairNoun = "SSH key"
	sshKeysDocs = "https://docs.selectel.ru/en/cloud-servers/manage/create-and-place-ssh-key/"
)

// keyPairNamePattern is the set of characters that the API accepts in a name,
// without the leading and trailing spaces that it rejects.
var keyPairNamePattern = regexp.MustCompile(`^[a-zA-Z0-9@._-]([a-zA-Z0-9@._ -]{0,253}[a-zA-Z0-9@._-])?$`)

func keyPairNameValidator() validator.String {
	return schemadoc.DescribeString(
		stringvalidator.RegexMatches(keyPairNamePattern,
			"must have from 1 to 255 Latin letters, digits, spaces and the characters @ . _ -, and cannot start or end with a space"),
		"The name has from 1 to 255 characters: Latin letters, digits, spaces, and `@`, `.`, `_`, `-`. It cannot start or end with a space.",
	)
}

type keyPairResource struct{ connection }

func NewKeyPairResource() resource.Resource { return &keyPairResource{} }

var (
	_ resource.Resource                = (*keyPairResource)(nil)
	_ resource.ResourceWithConfigure   = (*keyPairResource)(nil)
	_ resource.ResourceWithImportState = (*keyPairResource)(nil)
)

type keyPairModel struct {
	ID          types.String `tfsdk:"id"`
	ProjectID   types.String `tfsdk:"project_id"`
	Region      types.String `tfsdk:"region"`
	Name        types.String `tfsdk:"name"`
	PublicKey   types.String `tfsdk:"public_key"`
	Fingerprint types.String `tfsdk:"fingerprint"`
}

func (r *keyPairResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_compute_keypair_v2"
}

func (r *keyPairResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	resp.Diagnostics.Append(r.configure(req.ProviderData)...)
}

func (r *keyPairResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	docs := schemadoc.Resource{Name: keyPairNoun, Location: serverLocation}
	replace := []planmodifier.String{schemadoc.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Creates and manages a public SSH key in Cloud Servers using the v2 public API. " +
			"The key belongs to the service user configured in the provider and is available only in the specified pool. Supported key types are `ed25519`, `rsa`, `ecdsa`, and `dsa`. Changing any argument creates a new SSH key. " +
			"For more information about SSH keys, see the [official Selectel documentation](" + sshKeysDocs + ").",
		Attributes: map[string]schema.Attribute{
			"id":         docs.ComputedStable("Name of the SSH key."),
			"project_id": docs.ProjectID(),
			"region":     docs.Region(),
			"name": docs.String(schema.StringAttribute{
				Required:      true,
				Validators:    []validator.String{keyPairNameValidator()},
				PlanModifiers: replace,
			}, schemadoc.Field{
				Definition: "Name of the SSH key.",
				Behavior:   "The name must be unique among the service user's SSH keys in the pool. This name is also used as the resource ID for import.",
			}),
			"public_key": docs.String(schema.StringAttribute{
				Required:      true,
				Validators:    []validator.String{schemadoc.NonEmptyTrimmed()},
				PlanModifiers: replace,
			}, schemadoc.Field{
				Definition: "Public SSH key in OpenSSH format, for example, `ssh-ed25519 AAAA... user@host`.",
				Behavior:   "The provider does not generate SSH key pairs or store private keys.",
			}),
			"fingerprint": docs.ComputedStable("Fingerprint of the public SSH key."),
		},
	}
}

func (m *keyPairModel) observe(key *keypair.View) {
	m.ID = types.StringValue(key.Name)
	m.Name = types.StringValue(key.Name)
	m.PublicKey = types.StringValue(key.PublicKey)
	m.Fingerprint = types.StringValue(key.Fingerprint)
}

func (r *keyPairResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan keyPairModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	region := plan.Region.ValueString()
	client, err := r.client(ctx, plan.ProjectID.ValueString(), region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the Compute service", err.Error())
		return
	}
	name, publicKey := plan.Name.ValueString(), plan.PublicKey.ValueString()
	key, _, err := keypair.Import(ctx, client, name, publicKey)
	if sdk.IsKind(err, sdk.KindConflict) {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "SSH key already exists",
			fmt.Sprintf("%s. Import the SSH key with the ID %s to manage it, or choose another name.", withCauses(err), name))

		return
	}
	// The key is addressed by its name, so a request without a definite answer
	// is resolved by reading the key. The API stores the public key as sent, so
	// a key with another public key was uploaded by another request.
	key, err = recoverCreated(ctx, key, err, func(ctx context.Context) (*keypair.View, error) {
		found, _, err := keypair.Get(ctx, client, name)
		return found, err
	}, func(found *keypair.View) error {
		if found.PublicKey != publicKey {
			return fmt.Errorf("SSH key %s already exists with another public key", name)
		}

		return nil
	})
	if err != nil {
		resp.Diagnostics.Append(apiError("Create SSH key", region, err))
		return
	}
	plan.observe(key)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *keyPairResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state keyPairModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	region := state.Region.ValueString()
	client, err := r.client(ctx, state.ProjectID.ValueString(), region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the Compute service", err.Error())
		return
	}
	key, _, err := keypair.Get(ctx, client, state.ID.ValueString())
	if sdk.IsKind(err, sdk.KindNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(apiError("Read SSH key", region, err))
		return
	}
	state.observe(key)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update has nothing to change in place: every argument replaces the SSH key.
func (r *keyPairResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan keyPairModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *keyPairResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state keyPairModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	region := state.Region.ValueString()
	client, err := r.client(ctx, state.ProjectID.ValueString(), region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the Compute service", err.Error())
		return
	}
	if _, err := keypair.Delete(ctx, client, state.ID.ValueString()); err != nil && !sdk.IsKind(err, sdk.KindNotFound) {
		resp.Diagnostics.Append(apiError("Delete SSH key", region, err))
	}
}

func (r *keyPairResource) ImportState(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
) {
	r.importExisting(ctx, req.ID, importTarget{
		noun: "SSH key",
		missing: func(_, region string) string {
			return fmt.Sprintf("SSH key %q of the service user is not found in pool %s.", req.ID, region)
		},
		read: func(ctx context.Context, client *sdk.Client) error {
			_, _, err := keypair.Get(ctx, client, req.ID)
			return err
		},
	}, resp)
}

// dataConnection provides the identical configuration boundary to the lookups;
// each lookup keeps its own schema, model, selection and state write.
type dataConnection struct{ connection }

func (d *dataConnection) Configure(
	_ context.Context,
	req datasource.ConfigureRequest,
	resp *datasource.ConfigureResponse,
) {
	resp.Diagnostics.Append(d.configure(req.ProviderData)...)
}

type keyPairDataSource struct{ dataConnection }

func NewKeyPairDataSource() datasource.DataSource { return &keyPairDataSource{} }

type keyPairDataModel struct {
	ID          types.String `tfsdk:"id"`
	ProjectID   types.String `tfsdk:"project_id"`
	Region      types.String `tfsdk:"region"`
	Name        types.String `tfsdk:"name"`
	PublicKey   types.String `tfsdk:"public_key"`
	Fingerprint types.String `tfsdk:"fingerprint"`
	UserID      types.String `tfsdk:"user_id"`
}

func (d *keyPairDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_compute_keypair_v2"
}

func (d *keyPairDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	docs := schemadoc.DataSource{Name: keyPairNoun, Location: serverLocation}
	resp.Schema = dsschema.Schema{
		MarkdownDescription: "Provides information about a public SSH key in Cloud Servers. This data source finds a public SSH key belonging to the service user configured in the provider by name. " +
			"For more information about SSH keys, see the [official Selectel documentation](" + sshKeysDocs + ").",
		Attributes: map[string]dsschema.Attribute{
			"id":         docs.Computed("Name of the SSH key."),
			"project_id": docs.ProjectID(),
			"region":     docs.Region(),
			"name": docs.String(dsschema.StringAttribute{
				Required:   true,
				Validators: []validator.String{schemadoc.NonEmpty()},
			}, schemadoc.Field{
				Definition: "Name of the SSH key to search for.",
				Source:     schemadoc.FromOpenStackCLI("SSH key name", "openstack keypair list", "Name"),
			}),
			"public_key":  docs.Computed("Public SSH key."),
			"fingerprint": docs.Computed("Fingerprint of the public SSH key."),
			"user_id":     docs.Computed("Unique identifier of the service user that owns the SSH key."),
		},
	}
}

func (d *keyPairDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config keyPairDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	region := config.Region.ValueString()
	client, err := d.client(ctx, config.ProjectID.ValueString(), region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the Compute service", err.Error())
		return
	}
	name := config.Name.ValueString()
	key, _, err := keypair.Get(ctx, client, name)
	if sdk.IsKind(err, sdk.KindNotFound) {
		resp.Diagnostics.AddError("SSH key not found",
			fmt.Sprintf("SSH key %q of the service user is not found in pool %s.", name, region))

		return
	}
	if err != nil {
		resp.Diagnostics.Append(apiError("Read SSH key", region, err))
		return
	}
	config.ID = types.StringValue(key.Name)
	config.Name = types.StringValue(key.Name)
	config.PublicKey = types.StringValue(key.PublicKey)
	config.Fingerprint = types.StringValue(key.Fingerprint)
	config.UserID = types.StringValue(key.UserID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &config)...)
}
