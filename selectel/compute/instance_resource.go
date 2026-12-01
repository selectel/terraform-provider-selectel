package compute

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	sdk "github.com/selectel/compute-go/pkg/v1"
	"github.com/selectel/compute-go/pkg/v1/server"
)

func (r *instanceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state instanceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	clients, err := r.serverClients(ctx, state.ProjectID.ValueString(), state.Region.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Connect to the cloud", err.Error())
		return
	}
	exists, diags := state.refresh(ctx, clients)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		// A failed read says nothing about the server, so the state stays as it is.
		return
	}
	if !exists {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *instanceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state instanceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	duration, d := state.Timeouts.Delete(ctx, serverTimeouts.Delete)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	region := state.Region.ValueString()
	client, err := r.client(ctx, state.ProjectID.ValueString(), region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the Compute service", err.Error())
		return
	}
	id, err := recoverServerID(ctx, client, state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Find the created cloud server", withCauses(err))
		return
	}
	if state.StopBeforeDestroy.ValueBool() && state.PowerState.ValueString() == powerActive {
		// A graceful stop is a courtesy to the guest; the server is deleted anyway.
		if err := r.setPowerState(ctx, client, id, powerActive, powerShutoff); err != nil {
			resp.Diagnostics.AddWarning("Stop cloud server before deletion",
				fmt.Sprintf("The cloud server is deleted without a stop: %s", err))
		}
	}
	if _, err := server.Delete(ctx, client, id); err != nil {
		if sdk.IsKind(err, sdk.KindNotFound) {
			if err := confirmServerAbsent(ctx, client, id); err != nil {
				resp.Diagnostics.AddError("Delete cloud server", withCauses(err))
			}

			return
		}
		resp.Diagnostics.Append(apiError("Delete cloud server", region, err))

		return
	}
	if err := r.waitServerGone(ctx, client, id); err != nil {
		resp.Diagnostics.AddError("Wait for deleted cloud server", err.Error())
	}
}
