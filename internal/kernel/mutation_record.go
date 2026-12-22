package kernel

import (
	"context"
	"encoding/json"
	"time"

	"github.com/senumi-systems/undakit-engine/contract"
	"github.com/senumi-systems/undakit-engine/internal/db"
	"github.com/senumi-systems/undakit-engine/internal/doctype"
	"github.com/senumi-systems/undakit-engine/internal/policy"
	"github.com/senumi-systems/undakit-engine/internal/script"
)

// remove deletes the record the payload names, with its audit and history rows.
func (m *mutation) remove(ctx context.Context) *contract.Error {
	var p RecordUpdatePayload
	if err := json.Unmarshal(m.op.Payload, &p); err != nil {
		return contract.NewError(contract.CodeValidationFailed, "invalid record.delete payload")
	}
	if p.Name == "" {
		return contract.NewError(contract.CodeValidationFailed, "record.delete missing name")
	}
	scope := scopeForOperation(m.run.Reg, m.op, m.dt.Name, "delete")
	oldDoc, cerr := m.load(p.Name, scope) //nolint:contextcheck // the context travels in txMgr.Context
	if cerr != nil {
		return cerr
	}
	if err := m.run.Mgr.PrepareDelete(m.dt, oldDoc); err != nil { //nolint:contextcheck // the context travels in txMgr.Context
		return contract.NewError(contract.CodeValidationFailed, err.Error())
	}
	if claimErr := m.claim(); claimErr != nil {
		return claimErr
	}
	beforeHash := CanonicalDocHash(oldDoc.Fields)
	if err := m.run.Mgr.DeleteInTxWithScope(m.run.Tx, m.dt, p.Name, scope, oldDoc); err != nil { //nolint:contextcheck // the context travels in txMgr.Context
		return wrapORMError(err, m.k.dialect())
	}
	if hookErr := captureLifecycleHooks(ctx, m.run.Mgr, m.run.Tx, m.dt, lifecycleEvent{script.EventAfterDelete, oldDoc, nil}); hookErr != nil {
		return hookErr
	}
	row := m.k.buildAuditRow(m.op, m.def, m.run.OpID, auditOutcome{Doctype: m.dt.Name, DocName: oldDoc.Name, Status: contract.StatusCompleted})
	row.BeforeHash = beforeHash
	auditID, cerr := m.record(row, oldDoc, nil)
	if cerr != nil {
		return cerr
	}
	m.deletedDoc = oldDoc
	m.result = &ResultData{Doctype: m.dt.Name, Name: oldDoc.Name, Deleted: true, AuditID: auditID, Operation: m.run.OpID}
	return nil
}

// update changes the record the payload names and checks the result against
// its schema, workflow status and the caller's expected version.
func (m *mutation) update(ctx context.Context) *contract.Error {
	var p RecordUpdatePayload
	if err := json.Unmarshal(m.op.Payload, &p); err != nil {
		return contract.NewError(contract.CodeValidationFailed, "invalid record.update payload")
	}
	if p.Name == "" {
		return contract.NewError(contract.CodeValidationFailed, "record.update missing name")
	}
	if err := m.k.rejectWorkflowStateMutation(ctx, m.run.Tx, m.op, m.dt, p.Data); err != nil {
		return contract.NewError(contract.CodeValidationFailed, err.Error())
	}
	scope := scopeForOperation(m.run.Reg, m.op, m.dt.Name, "write")
	oldDoc, cerr := m.load(p.Name, scope) //nolint:contextcheck // the context travels in txMgr.Context
	if cerr != nil {
		return cerr
	}
	// Compare the caller's canonical modified-time token while the row is
	// protected by this transaction; Revision is a separate internal counter.
	if versionErr := m.checkVersion(oldDoc); versionErr != nil {
		return versionErr
	}
	doc, cerr := m.prepareUpdate(ctx, oldDoc, p.Data)
	if cerr != nil {
		return cerr
	}
	return m.saveUpdate(ctx, doc, oldDoc, scope)
}

// prepareUpdate returns a copy of the record with the payload applied, after
// the hooks, workflow status guard and schema validation have passed.
func (m *mutation) prepareUpdate(ctx context.Context, oldDoc *doctype.Document, data json.RawMessage) (*doctype.Document, *contract.Error) {
	op, dt, txMgr := m.op, m.dt, m.run.Mgr
	doc := cloneDoc(oldDoc)
	if err := applyData(dt, doc, data, m.run.Reg, !op.Context.AllowReadOnlyFields); err != nil {
		return nil, contract.NewError(contract.CodeValidationFailed, err.Error())
	}
	if err := dt.BindBusinessScope(doc, op.Context.BusinessScope, false, oldDoc); err != nil {
		return nil, contract.NewError(contract.CodePermissionDenied, err.Error())
	}
	doc.IsNew = false
	if err := txMgr.RunHooksForValidate(dt, doc, oldDoc); err != nil { //nolint:contextcheck // the context travels in txMgr.Context
		return nil, contract.NewError(contract.CodeValidationFailed, err.Error())
	}
	if err := m.k.rejectWorkflowStateChange(ctx, m.run.Tx, op, dt, docChange{oldDoc, doc}); err != nil {
		return nil, contract.NewError(contract.CodeValidationFailed, err.Error())
	}
	check := documentCheck{Old: oldDoc, References: op.Context.BusinessReferenceValidator, Snapshots: op.Context.HistoricalSnapshotValidator}
	if verrs := validateOperationDocument(txMgr, dt, doc, m.run.Reg, check); verrs.HasErrors() { //nolint:contextcheck // the context travels in txMgr.Context
		return nil, validationContractError(verrs)
	}
	return doc, nil
}

// saveUpdate persists the updated record with its audit and history rows.
func (m *mutation) saveUpdate(ctx context.Context, doc, oldDoc *doctype.Document, scope policy.RowScope) *contract.Error {
	if err := m.run.Mgr.PrepareSave(m.dt, doc, oldDoc); err != nil { //nolint:contextcheck // the context travels in txMgr.Context
		return contract.NewError(contract.CodeValidationFailed, err.Error())
	}
	if claimErr := m.claim(); claimErr != nil {
		return claimErr
	}
	beforeHash := CanonicalDocHash(oldDoc.Fields)
	afterHash := CanonicalDocHash(doc.Fields)
	if err := m.run.Mgr.SaveInTxWithScope(m.run.Tx, m.dt, doc, m.user, scope, oldDoc); err != nil { //nolint:contextcheck // the context travels in txMgr.Context
		return wrapExpectedVersionORMError(err, m.op, m.k.dialect())
	}
	if cerr := m.applyStatusEffect(ctx, m.dt, oldDoc, doc); cerr != nil {
		return cerr
	}
	if hookErr := captureLifecycleHooks(ctx, m.run.Mgr, m.run.Tx, m.dt, lifecycleEvent{script.EventAfterSave, doc, oldDoc}); hookErr != nil {
		return hookErr
	}
	row := m.k.buildAuditRow(m.op, m.def, m.run.OpID, auditOutcome{Doctype: m.dt.Name, DocName: doc.Name, Status: contract.StatusCompleted})
	row.BeforeHash = beforeHash
	row.AfterHash = afterHash
	auditID, cerr := m.record(row, oldDoc, doc)
	if cerr != nil {
		return cerr
	}
	m.result = &ResultData{Doctype: m.dt.Name, Name: doc.Name, Created: false, Document: doc.ToMap(), AuditID: auditID, Operation: m.run.OpID}
	m.savedDoc, m.savedOldDoc = doc, oldDoc
	return nil
}

// create inserts the record the payload describes. A public form submission
// keeps only the fields the doctype publishes.
func (m *mutation) create(ctx context.Context) *contract.Error {
	if m.op.Command == CommandPublicFormSubmit {
		return m.submitPublicForm(ctx)
	}
	var p RecordCreatePayload
	if err := json.Unmarshal(m.op.Payload, &p); err != nil {
		return contract.NewError(contract.CodeValidationFailed, "invalid record.create payload")
	}
	if m.op.Command == CommandPublicFormSubmit {
		data, cerr := m.publicFormData(p.Data)
		if cerr != nil {
			return cerr
		}
		p.Data = data
	}
	doc, cerr := m.prepareCreate(ctx, p.Data)
	if cerr != nil {
		return cerr
	}
	return m.insert(ctx, doc)
}

// submitPublicForm validates answers against the view's configured source
// DocType, then stores them in the shared tenant response table. The receipt,
// response and audit row share the command transaction.
func (m *mutation) submitPublicForm(ctx context.Context) *contract.Error {
	var p RecordCreatePayload
	if err := json.Unmarshal(m.op.Payload, &p); err != nil || p.PublicRoute == "" {
		return contract.NewError(contract.CodeValidationFailed, "invalid public form submission")
	}
	view := m.run.Reg.Views.GetByRoute(p.PublicRoute)
	if view == nil || view.Name == "" || view.SourceDocType != m.dt.Name {
		return ErrPermission
	}
	filtered, cerr := m.publicFormData(p.Data)
	if cerr != nil {
		return cerr
	}
	if validationErr := validatePublicFormAnswers(view.Components, filtered); validationErr != nil {
		return validationErr
	}
	doc, cerr := m.prepareCreate(ctx, filtered)
	if cerr != nil {
		return cerr
	}
	if claimErr := m.claim(); claimErr != nil {
		return claimErr
	}
	responseID := contract.NewEventID()
	version := m.op.Context.ConfigRevision
	if version == 0 {
		version = p.FormRevision
	}
	query := `INSERT INTO _undakit_form_response (id,site,form_name,route,form_version,answers,created_at) VALUES (?,?,?,?,?,?,?)`
	if _, err := m.run.Tx.ExecContext(ctx, db.Rebind(m.k.dialect(), query), responseID, m.op.Context.Site, view.Name, view.Route, version, string(filtered), time.Now().UTC()); err != nil {
		return contract.NewError(contract.CodeDependencyUnavailable, "could not store form response")
	}
	row := m.k.buildAuditRow(m.op, m.def, m.run.OpID, auditOutcome{Doctype: m.dt.Name, DocName: responseID, Status: contract.StatusCompleted})
	auditID, err := m.k.writeAudit(m.run.Tx, row)
	if err != nil {
		return contract.NewError(contract.CodeInternal, "audit write failed")
	}
	m.result = &ResultData{Doctype: m.dt.Name, Name: responseID, Created: true, Document: doc.ToMap(), AuditID: auditID, Operation: m.run.OpID}
	return nil
}

// publicFormData drops every submitted field the doctype does not publish.
func (m *mutation) publicFormData(raw json.RawMessage) (json.RawMessage, *contract.Error) {
	var submitted map[string]any
	if err := json.Unmarshal(raw, &submitted); err != nil {
		return nil, contract.NewError(contract.CodeValidationFailed, "public form data must be an object")
	}
	publicFields := m.dt.PublicFieldSet()
	filtered := make(map[string]any, len(submitted))
	for field, value := range submitted {
		if publicFields[field] {
			filtered[field] = value
		}
	}
	data, _ := json.Marshal(filtered)
	return data, nil
}

// prepareCreate returns the new record built from the payload data, after the
// hooks, workflow initial state and schema validation have passed.
func (m *mutation) prepareCreate(ctx context.Context, data json.RawMessage) (*doctype.Document, *contract.Error) {
	op, dt, txMgr := m.op, m.dt, m.run.Mgr
	doc := doctype.NewDocument(dt.Name)
	if err := m.k.rejectWorkflowStateOnCreate(ctx, m.run.Tx, op, dt, data); err != nil {
		return nil, contract.NewError(contract.CodeValidationFailed, err.Error())
	}
	if err := applyData(dt, doc, data, m.run.Reg, false); err != nil {
		return nil, contract.NewError(contract.CodeValidationFailed, err.Error())
	}
	if err := dt.BindBusinessScope(doc, op.Context.BusinessScope, true, nil); err != nil {
		return nil, contract.NewError(contract.CodePermissionDenied, err.Error())
	}
	setDefaultValues(dt, doc)
	if err := txMgr.RunHooksForValidate(dt, doc, nil); err != nil { //nolint:contextcheck // the context travels in txMgr.Context
		return nil, contract.NewError(contract.CodeValidationFailed, err.Error())
	}
	if err := m.k.initializeWorkflowStateOnCreate(ctx, m.run.Tx, op, dt, doc); err != nil {
		return nil, contract.NewError(contract.CodeValidationFailed, err.Error())
	}
	check := documentCheck{Old: nil, References: op.Context.BusinessReferenceValidator, Snapshots: op.Context.HistoricalSnapshotValidator}
	if verrs := validateOperationDocument(txMgr, dt, doc, m.run.Reg, check); verrs.HasErrors() { //nolint:contextcheck // the context travels in txMgr.Context
		return nil, validationContractError(verrs)
	}
	if err := txMgr.PrepareInsert(m.run.Tx, dt, doc); err != nil { //nolint:contextcheck // the context travels in txMgr.Context
		return nil, contract.NewError(contract.CodeValidationFailed, err.Error())
	}
	return doc, nil
}

// insert persists the new record with its audit and history rows.
func (m *mutation) insert(ctx context.Context, doc *doctype.Document) *contract.Error {
	if claimErr := m.claim(); claimErr != nil {
		return claimErr
	}
	afterHash := CanonicalDocHash(doc.Fields)
	if err := m.run.Mgr.InsertInTx(m.run.Tx, m.dt, doc, m.owner, m.user); err != nil { //nolint:contextcheck // the context travels in txMgr.Context
		return wrapORMError(err, m.k.dialect())
	}
	if hookErr := captureLifecycleHooks(ctx, m.run.Mgr, m.run.Tx, m.dt, lifecycleEvent{script.EventAfterInsert, doc, nil}); hookErr != nil {
		return hookErr
	}
	if hookErr := captureLifecycleHooks(ctx, m.run.Mgr, m.run.Tx, m.dt, lifecycleEvent{script.EventAfterSave, doc, nil}); hookErr != nil {
		return hookErr
	}
	doc.IsNew = false
	row := m.k.buildAuditRow(m.op, m.def, m.run.OpID, auditOutcome{Doctype: m.dt.Name, DocName: doc.Name, Status: contract.StatusCompleted})
	row.AfterHash = afterHash
	auditID, cerr := m.record(row, nil, doc)
	if cerr != nil {
		return cerr
	}
	m.result = &ResultData{Doctype: m.dt.Name, Name: doc.Name, Created: true, Document: doc.ToMap(), AuditID: auditID, Operation: m.run.OpID}
	m.insertedDocs = append(m.insertedDocs, doc)
	return nil
}
