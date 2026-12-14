package main

import (
	"github.com/pravo-systems/pravo/internal/report"
	"github.com/pravo-systems/pravo/pravo"
)

// driftReport is the report of "pravo drift --markdown". A proposal that holds a plan
// adds the plan, as "pravo plan --markdown" prints it.
func driftReport(rep *pravo.DriftReport, proposal *driftProposal) string {
	var fix *report.Proposal
	if proposal != nil && proposal.Plan != nil {
		fix = &report.Proposal{Plan: proposal.Plan, Options: report.PlanOptions{Title: "pravo plan that puts them back", Refused: proposal.Refused}}
		if proposal.Stored != nil {
			fix.Options.ID, fix.Options.Expires, fix.Options.Apply = proposal.Stored.ID, proposal.Stored.Expires, proposal.Stored.ApplyCommand
		}
	}
	return report.Drift(rep, fix)
}
