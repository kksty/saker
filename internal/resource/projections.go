package resource

import (
	"strconv"
	"time"

	"github.com/kksty/saker/internal/access"
	"github.com/kksty/saker/internal/model"
)

func (s *Service) resourceForEntry(entry access.Entry) (model.Resource, error) {
	if entry.Kind == "browser" {
		return s.resourceForBrowser(entry)
	}
	return s.resourceForMaterial(entry), nil
}

func (s *Service) resourceForBrowser(entry access.Entry) (model.Resource, error) {
	detail := map[string]string{}
	setDetail(detail, "name", entry.Name)
	setDetail(detail, "profile", entry.Profile)
	setDetail(detail, "site", entry.Origin)
	row := model.Resource{
		ID:        ID(model.ResourceKindBrowser, entry.ID),
		Kind:      model.ResourceKindBrowser,
		Ref:       entry.Origin,
		IntentID:  entry.IntentID,
		State:     model.ResourceStateFree,
		UpdatedAt: entry.CreatedAt,
	}
	lease := entry.Lease
	if lease == nil {
		row.Detail = emptyToNil(detail)
		row.Query = queryFor(row.ID)
		return row, nil
	}
	row.Version = lease.ID
	row.HolderRunID = lease.RunID
	row.Generation = lease.Generation
	row.UpdatedAt = lease.AcquiredAt
	if lease.IntentID != "" {
		row.IntentID = lease.IntentID
	}
	setDetail(detail, "holder", lease.Owner)
	row.State = model.ResourceStateHeld

	if s.Runtime != nil && s.Runtime.BrowserCommandActive(entry.ID) {
		row.State = model.ResourceStateBusy
		row.Detail = emptyToNil(detail)
		row.Query = queryFor(row.ID)
		return row, nil
	}
	recovery := false
	if lease.RunID != "" {
		run, ok := s.Ledger.GetRun(lease.RunID)
		if !ok || run.Status != model.RunRunning {
			recovery = true
		} else if lease.IntentID != "" && run.IntentID != "" && run.IntentID != lease.IntentID {
			recovery = true
			setDetail(detail, "issue", "占用记录与持有 run 不一致，需操作员核对")
		} else if lease.IntentID != "" {
			if in, ok := s.Ledger.GetIntent(lease.IntentID); ok && in.RunID != "" && in.RunID != lease.RunID {
				recovery = true
				setDetail(detail, "issue", "占用记录不是该意图当前 run，需操作员核对")
			}
		}
	}
	if !recovery && s.Runtime != nil {
		pending, err := s.Runtime.BrowserControlPending(entry.ID)
		if err != nil || pending {
			recovery = true
		}
	}
	if recovery {
		row.State = model.ResourceStateRecovery
	}
	row.Detail = emptyToNil(detail)
	row.Query = queryFor(row.ID)
	return row, nil
}

func (s *Service) resourceForMaterial(entry access.Entry) model.Resource {
	detail := map[string]string{}
	setDetail(detail, "name", entry.Name)
	setDetail(detail, "material_kind", entry.Kind)
	setDetail(detail, "profile", entry.Profile)
	setDetail(detail, "site", entry.Origin)
	row := model.Resource{
		ID:        ID(model.ResourceKindMaterial, entry.ID),
		Kind:      model.ResourceKindMaterial,
		Ref:       entry.Origin,
		IntentID:  entry.IntentID,
		State:     model.ResourceStateFree,
		UpdatedAt: entry.CreatedAt,
		Detail:    emptyToNil(detail),
	}
	row.Query = queryFor(row.ID)
	return row
}

func (s *Service) resourceForWait(in model.Intent) (model.Resource, bool) {
	if in.Wait == nil || in.Wait.Operator == nil {
		return model.Resource{}, false
	}
	operator := in.Wait.Operator
	row := model.Resource{
		ID:          ID(model.ResourceKindWait, operator.ID),
		Kind:        model.ResourceKindWait,
		IntentID:    in.ID,
		HolderRunID: in.Wait.RegisteredByRun,
		State:       model.ResourceStatePending,
		UpdatedAt:   timestamp(nil, in.Wait.RegisteredAt),
	}
	if run, ok := s.Ledger.GetRun(in.Wait.RegisteredByRun); ok {
		row.Generation = run.Generation
	}
	detail := map[string]string{}
	setDetail(detail, "access_count", strconv.Itoa(len(operator.AccessIDs)))
	if operator.CompletedAt != nil {
		resolution := operator.Resolution
		if resolution == "" {
			resolution = model.OperatorCompleted
		}
		if resolution == model.OperatorUnavailable {
			row.State = model.ResourceStateUnavailable
		} else {
			row.State = model.ResourceStateCompleted
		}
		row.Version = operator.CompletedAt.UTC().Format(time.RFC3339Nano) + "/" + resolution
		row.UpdatedAt = *operator.CompletedAt
		setDetail(detail, "resolution", resolution)
	}
	row.Detail = emptyToNil(detail)
	row.Query = queryFor(row.ID)
	return row, true
}

func (s *Service) resourceForAction(action model.ExternalAction) model.Resource {
	row := model.Resource{
		ID:          ID(model.ResourceKindAction, action.ID),
		Kind:        model.ResourceKindAction,
		Ref:         action.Name,
		IntentID:    action.IntentID,
		HolderRunID: action.RunID,
		Generation:  action.Generation,
		Version:     number(action.Version),
		UpdatedAt:   action.UpdatedAt,
	}
	switch action.State {
	case model.ActionStarted:
		row.State = model.ResourceStateBusy
	case model.ActionCompleted:
		row.State = model.ResourceStateCompleted
	default:
		row.State = model.ResourceStateUnknown
	}
	detail := map[string]string{}
	setDetail(detail, "name", action.Name)
	setDetail(detail, "entity_ref", action.EntityRef)
	setDetail(detail, "result_ref", action.ResultRef)
	setDetail(detail, "resolved_by_run", action.ResolvedByRun)
	row.Detail = emptyToNil(detail)
	row.Query = queryFor(row.ID)
	return row
}

func (s *Service) resourceForSession(in model.Intent) (model.Resource, bool) {
	if in.RunID == "" {
		return model.Resource{}, false
	}
	run, ok := s.Ledger.GetRun(in.RunID)
	if !ok || run.Purpose != "" {
		return model.Resource{}, false
	}
	return s.resourceForRun(run), true
}

func (s *Service) resourceForRun(run model.Run) model.Resource {
	row := model.Resource{
		ID:          ID(model.ResourceKindSession, run.ID),
		Kind:        model.ResourceKindSession,
		IntentID:    run.IntentID,
		HolderRunID: run.ID,
		Generation:  run.Generation,
		Version:     run.ID,
		UpdatedAt:   timestamp(run.EndedAt, run.StartedAt),
	}
	switch run.Status {
	case model.RunRunning:
		row.State = model.ResourceStateBusy
	case model.RunDone:
		row.State = model.ResourceStateFree
	case model.RunCanceled:
		if run.CancelCause == model.CancelCauseRestart {
			row.State = model.ResourceStateRecovery
		} else {
			row.State = model.ResourceStateFree
		}
	case model.RunFailed:
		row.State = model.ResourceStateUnknown
	default:
		row.State = model.ResourceStateUnknown
	}
	detail := map[string]string{}
	setDetail(detail, "profile", run.Profile)
	setDetail(detail, "resolved_profile", run.ResolvedProfile)
	setDetail(detail, "model", run.Model)
	setDetail(detail, "continued_from", run.ContinuedFrom)
	row.Detail = emptyToNil(detail)
	row.Query = queryFor(row.ID)
	return row
}

func queryFor(id string) string { return "/api/resources/" + id }

func emptyToNil(detail map[string]string) map[string]string {
	if len(detail) == 0 {
		return nil
	}
	return detail
}
