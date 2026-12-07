package compute

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	sdk "github.com/selectel/compute-go/pkg/v1"
	"github.com/selectel/compute-go/pkg/v1/flavor"
	"github.com/selectel/compute-go/pkg/v1/server"
)

// updateStep is one change of the server in place. apply makes the change in
// the cloud, and record writes its result to the state model, so a later
// failure keeps what is already done.
type updateStep struct {
	summary string
	needed  bool
	apply   func() error
	record  func(state *instanceModel)
}

// Update changes the server in place, one step at a time. The server is brought
// to the active power state first when the plan asks for it, and leaves active
// last: the steps in between need a running server or do not depend on it.
func (r *instanceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior instanceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	// A write-only value is in the configuration only.
	var password types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("admin_pass_wo"), &password)...)
	duration, d := plan.Timeouts.Update(ctx, serverTimeouts.Update)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	clients, err := r.serverClients(ctx, plan.ProjectID.ValueString(), plan.Region.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Connect to the cloud", err.Error())
		return
	}
	plan.AdminPass = types.StringNull()
	id, err := recoverServerID(ctx, clients.compute, prior.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Find the created cloud server", withCauses(err))
		return
	}
	prior.ID, plan.ID = types.StringValue(id), types.StringValue(id)
	// The arguments that only the provider uses change without a request.
	state := prior
	state.StopBeforeDestroy, state.Timeouts = plan.StopBeforeDestroy, plan.Timeouts

	for _, step := range r.updateSteps(ctx, clients, &plan, &prior, password.ValueString()) {
		if !step.needed {
			continue
		}
		if err := step.apply(); err != nil {
			resp.Diagnostics.AddError(step.summary, err.Error())
			// Show the server as it is now, with the steps done so far.
			if _, diags := state.refresh(ctx, clients); !diags.HasError() {
				resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			}

			return
		}
		step.record(&state)
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	// Every step is done, so the server matches the plan; the read fills the
	// values that the API computes.
	exists, diags := plan.refresh(ctx, clients)
	resp.Diagnostics.Append(diags...)
	if !exists {
		resp.Diagnostics.AddError("Read cloud server", fmt.Sprintf("Cloud server %s disappeared during the update.", prior.ID.ValueString()))
		return
	}
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// updateSteps lists the steps in the order in which they are applied.
func (r *instanceResource) updateSteps(
	ctx context.Context, clients serverClients, plan, prior *instanceModel, password string,
) []updateStep {
	client, id := clients.compute, prior.ID.ValueString()
	wantedPower, currentPower := plan.PowerState.ValueString(), prior.PowerState.ValueString()
	powerChanges := wantedPower != currentPower && slices.Contains(settablePowerStates, currentPower)
	setPower := func() error { return r.setPowerState(ctx, client, id, currentPower, wantedPower) }
	recordPower := func(state *instanceModel) { state.PowerState = plan.PowerState }

	changedMetadata, removedMetadata := mapChanges(ctx, prior.Metadata, plan.Metadata)
	addedTags, removedTags := setChanges(ctx, prior.Tags, plan.Tags)
	leavesGroup := groupOf(ctx, prior.SchedulerHints).ValueString() != "" && groupOf(ctx, plan.SchedulerHints).ValueString() == ""
	flavorChanges := !plan.FlavorID.Equal(prior.FlavorID) || !plan.FlavorName.Equal(prior.FlavorName)
	imageChanges := !plan.ImageID.Equal(prior.ImageID) || !plan.ImageName.Equal(prior.ImageName)

	return []updateStep{
		{
			summary: "Set the power state of the cloud server",
			needed:  powerChanges && wantedPower == powerActive,
			apply:   setPower, record: recordPower,
		},
		{
			summary: "Update the name and the user data of the cloud server",
			needed:  !plan.Name.Equal(prior.Name) || !plan.UserData.Equal(prior.UserData),
			apply:   func() error { return renameAndSetUserData(ctx, client, id, plan, prior) },
			record:  func(state *instanceModel) { state.Name, state.UserData = plan.Name, plan.UserData },
		},
		{
			summary: "Update the metadata of the cloud server",
			needed:  len(changedMetadata) != 0 || len(removedMetadata) != 0,
			apply:   func() error { return updateMetadata(ctx, client, id, changedMetadata, removedMetadata) },
			record:  func(state *instanceModel) { state.Metadata = plan.Metadata },
		},
		{
			summary: "Update the tags of the cloud server",
			needed:  len(addedTags) != 0 || len(removedTags) != 0,
			apply:   func() error { return updateTags(ctx, client, id, addedTags, removedTags) },
			record:  func(state *instanceModel) { state.Tags = plan.Tags },
		},
		{
			summary: "Change the preemptible mode of the cloud server",
			needed:  !plan.Preemptible.Equal(prior.Preemptible),
			apply:   func() error { return r.setPreemptible(ctx, client, id, plan.Preemptible.ValueBool()) },
			record:  func(state *instanceModel) { state.Preemptible = plan.Preemptible },
		},
		{
			summary: "Take the cloud server out of its placement group",
			needed:  leavesGroup,
			apply:   func() error { return leaveGroup(ctx, client, id) },
			record:  func(state *instanceModel) { state.SchedulerHints = plan.SchedulerHints },
		},
		{
			summary: "Change the administrator password of the cloud server",
			needed:  !plan.AdminPassVersion.Equal(prior.AdminPassVersion) && !plan.AdminPassVersion.IsNull(),
			apply:   func() error { return r.changePassword(ctx, client, id, password) },
			record:  func(state *instanceModel) { state.AdminPassVersion = plan.AdminPassVersion },
		},
		{
			summary: "Change the flavor of the cloud server",
			needed:  flavorChanges,
			apply:   func() error { return r.resize(ctx, client, id, plan) },
			record:  func(state *instanceModel) { state.FlavorID, state.FlavorName = plan.FlavorID, plan.FlavorName },
		},
		{
			summary: "Rebuild the cloud server from the image",
			needed:  imageChanges,
			apply:   func() error { return r.rebuild(ctx, clients, id, plan) },
			record:  func(state *instanceModel) { state.ImageID, state.ImageName = plan.ImageID, plan.ImageName },
		},
		{
			summary: "Set the power state of the cloud server",
			needed:  powerChanges && wantedPower != powerActive,
			apply:   setPower, record: recordPower,
		},
	}
}

func renameAndSetUserData(ctx context.Context, client *sdk.Client, id string, plan, prior *instanceModel) error {
	opts := server.UpdateOpts{}
	if !plan.Name.Equal(prior.Name) {
		name := plan.Name.ValueString()
		opts.Name = &name
	}
	if !plan.UserData.Equal(prior.UserData) {
		if userData := encodeUserData(plan.UserData.ValueString()); userData != "" {
			opts.UserData = &userData
		} else {
			opts.ClearUserData = true
		}
	}
	_, _, err := server.Update(ctx, client, id, opts)

	return wrapAPI(err)
}

// updateMetadata touches only the configured keys: a full replacement would
// drop the keys set outside Terraform and the hidden service keys.
func updateMetadata(ctx context.Context, client *sdk.Client, id string, changed map[string]string, removed []string) error {
	if len(changed) != 0 {
		if _, _, err := server.SetMetadata(ctx, client, id, changed); err != nil {
			return wrapAPI(err)
		}
	}
	for _, key := range removed {
		if _, err := server.DeleteMetadatum(ctx, client, id, key); err != nil && !sdk.IsKind(err, sdk.KindNotFound) {
			return fmt.Errorf("delete the metadata key %s: %w", key, wrapAPI(err))
		}
	}

	return nil
}

// updateTags changes tags one by one: a full replacement would drop the tags
// set outside Terraform and the preemptible tag.
func updateTags(ctx context.Context, client *sdk.Client, id string, added, removed []string) error {
	for _, tag := range added {
		if _, err := server.AddTag(ctx, client, id, tag); err != nil {
			return fmt.Errorf("add the tag %s: %w", tag, wrapAPI(err))
		}
	}
	for _, tag := range removed {
		if _, err := server.DeleteTag(ctx, client, id, tag); err != nil && !sdk.IsKind(err, sdk.KindNotFound) {
			return fmt.Errorf("delete the tag %s: %w", tag, wrapAPI(err))
		}
	}

	return nil
}

// setPreemptible adds or removes the tag by which the cloud marks a preemptible server.
func (r *instanceResource) setPreemptible(ctx context.Context, client *sdk.Client, id string, preemptible bool) error {
	if preemptible {
		_, err := server.AddTag(ctx, client, id, preemptibleTag)

		return wrapAPI(err)
	}
	_, err := server.DeleteTag(ctx, client, id, preemptibleTag)
	switch {
	case sdk.IsKind(err, sdk.KindNotFound):
		return nil
	case err != nil:
		return wrapAPI(err)
	}

	return r.waitForbidTime(ctx, client, id)
}

// waitForbidTime waits until the cloud records when the server may become
// preemptible again: the cloud takes the server out of the preemptible mode
// after the tag is removed and only then sets the time. A pool without such a
// period does not return the field, and the wait ends at once. If the cloud
// fails, it restores the tag.
func (r *instanceResource) waitForbidTime(ctx context.Context, client *sdk.Client, id string) error {
	const pending, done = "pending", "done"
	deadline, _ := ctx.Deadline()
	wait := retry.StateChangeConf{
		Pending:      []string{pending},
		Target:       []string{done},
		Timeout:      time.Until(deadline),
		PollInterval: r.pollInterval,
		Refresh: func() (any, string, error) {
			current, _, err := server.Get(ctx, client, id)
			switch {
			case isTransient(err):
				return id, pending, nil
			case err != nil:
				return nil, "", fmt.Errorf("observe cloud server %s: %w", id, err)
			case slices.Contains(current.Tags, preemptibleTag):
				return nil, "", fmt.Errorf("the cloud kept cloud server %s preemptible", id)
			case current.PreemptibleForbiddenUntil.Reported && current.PreemptibleForbiddenUntil.Time == "":
				return id, pending, nil
			}

			return id, done, nil
		},
	}
	if _, err := wait.WaitForStateContext(ctx); err != nil {
		if timedOut(err) {
			return fmt.Errorf("wait for cloud server %s: the cloud did not report when it may become preemptible again", id)
		}

		return err
	}

	return nil
}

func (r *instanceResource) changePassword(ctx context.Context, client *sdk.Client, id, password string) error {
	if _, err := server.ChangePassword(ctx, client, id, password); err != nil {
		return wrapAPI(err)
	}
	_, err := r.waitIdle(ctx, client, id)

	return err
}

// rebuild replaces the content of the local disk with the image of the plan.
func (r *instanceResource) rebuild(ctx context.Context, clients serverClients, id string, plan *instanceModel) error {
	imageID, err := resolveImage(ctx, clients, plan.ImageID, plan.ImageName)
	if err != nil {
		return err
	}
	if _, err := server.Rebuild(ctx, clients.compute, id, server.RebuildOpts{ImageID: imageID}); err != nil {
		return wrapAPI(err)
	}
	_, err = r.waitIdle(ctx, clients.compute, id)

	return err
}

// wrapAPI makes the cause of an SDK error visible in a diagnostic.
func wrapAPI(err error) error {
	if err == nil {
		return nil
	}

	return fmt.Errorf("%s", withCauses(err))
}

// leaveGroup takes the server out of its placement group. The API answers with
// an invalid request both when the server is not in a group and for other
// refusals, so the groups of the server decide which one it is.
func leaveGroup(ctx context.Context, client *sdk.Client, id string) error {
	_, err := server.LeaveServerGroup(ctx, client, id)
	if err == nil || !sdk.IsKind(err, sdk.KindInvalidRequest) {
		return wrapAPI(err)
	}
	current, _, readErr := server.Get(ctx, client, id)
	if readErr != nil {
		return fmt.Errorf("%s; read the placement group of the cloud server: %s", withCauses(err), withCauses(readErr))
	}
	if len(current.ServerGroups) == 0 {
		return nil
	}

	return wrapAPI(err)
}

// waitIdle waits until the operation that the API has accepted is over: the
// server has no task and is running or stopped.
func (r *instanceResource) waitIdle(ctx context.Context, client *sdk.Client, id string) (*server.View, error) {
	return r.waitOperation(ctx, client, id, func(current *server.View) (bool, error) {
		return current.Status == statusActive || current.Status == statusShutoff, nil
	})
}

// resize changes the flavor and confirms the change unless the cloud has
// confirmed it itself. Either way the server ends with the new flavor.
func (r *instanceResource) resize(ctx context.Context, client *sdk.Client, id string, plan *instanceModel) error {
	flavorID, err := resolveFlavor(ctx, client, plan.FlavorID, plan.FlavorName)
	if err != nil {
		return err
	}
	wanted, _, err := flavor.Get(ctx, client, flavorID)
	if err != nil {
		return wrapAPI(err)
	}
	if _, err := server.Resize(ctx, client, id, flavorID); err != nil {
		return wrapAPI(err)
	}
	resized := func(current *server.View) (bool, error) {
		settled := current.Status == statusActive || current.Status == statusShutoff
		switch {
		case current.Status == statusVerifyResize:
			return true, nil
		case settled && current.Flavor.OriginalName == wanted.Name:
			return true, nil
		case settled:
			return false, fmt.Errorf("the flavor change of cloud server %s was not performed: the flavor is still %s: %s",
				id, current.Flavor.OriginalName, serverFault(current))
		}

		return false, nil
	}
	current, err := r.waitOperation(ctx, client, id, resized)
	if err != nil {
		return err
	}
	if current.Status != statusVerifyResize {
		return nil
	}
	if _, err := server.ConfirmResize(ctx, client, id); err != nil &&
		!sdk.IsKind(err, sdk.KindConflict) && !sdk.IsKind(err, sdk.KindInvalidRequest) {
		return wrapAPI(err)
	}
	// A conflict means that the cloud has confirmed the change first; the
	// result is checked by the flavor of the server either way.
	_, err = r.waitOperation(ctx, client, id, func(current *server.View) (bool, error) {
		if current.Status == statusVerifyResize {
			return false, nil
		}

		return resized(current)
	})

	return err
}

// mapChanges are the keys to set and the keys to delete to turn one map of
// configured values into another.
func mapChanges(ctx context.Context, prior, plan types.Map) (map[string]string, []string) {
	var before, after map[string]string
	prior.ElementsAs(ctx, &before, false)
	plan.ElementsAs(ctx, &after, false)
	changed := map[string]string{}
	for key, value := range after {
		if old, ok := before[key]; !ok || old != value {
			changed[key] = value
		}
	}
	var removed []string
	for key := range before {
		if _, ok := after[key]; !ok {
			removed = append(removed, key)
		}
	}
	slices.Sort(removed)

	return changed, removed
}

// setChanges are the values to add and to delete to turn one set into another.
func setChanges(ctx context.Context, prior, plan types.Set) ([]string, []string) {
	var before, after []string
	prior.ElementsAs(ctx, &before, false)
	plan.ElementsAs(ctx, &after, false)
	var added, removed []string
	for _, value := range after {
		if !slices.Contains(before, value) {
			added = append(added, value)
		}
	}
	for _, value := range before {
		if !slices.Contains(after, value) {
			removed = append(removed, value)
		}
	}
	slices.Sort(added)
	slices.Sort(removed)

	return added, removed
}
