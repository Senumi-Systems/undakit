package api

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/senumi-systems/undakit-engine/internal/auth"
	"github.com/senumi-systems/undakit-engine/internal/doctype"
)

func TestEmailRecipientResolvesVerifiedUserAndRejectsMultipleAddresses(t *testing.T) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Set("user_obj", &auth.User{Email: "owner@example.test"})
	if got, err := emailRecipient(ctx, "me"); err != nil || got != "owner@example.test" {
		t.Fatalf("self recipient = %q, %v", got, err)
	}
	for _, value := range []string{"Person <person@example.test>", "one@example.test, two@example.test", "person@example.test\r\nBcc: other@example.test"} {
		if _, err := emailRecipient(ctx, value); err == nil {
			t.Errorf("emailRecipient(%q) accepted an unsafe or ambiguous address", value)
		}
	}
}

func TestRecordEmailFieldsOnlyAllowsVisibleScalarFields(t *testing.T) {
	dt := &doctype.DocType{TitleField: "subject", Fields: []doctype.Field{
		{Fieldname: "subject", Fieldtype: "Data", InListView: true},
		{Fieldname: "secret", Fieldtype: "Data", Hidden: true},
		{Fieldname: "password", Fieldtype: "Password"},
		{Fieldname: "items", Fieldtype: "Table"},
	}}
	got, err := recordEmailFields(dt, nil)
	if err != nil || len(got) != 1 || got[0] != "subject" {
		t.Fatalf("default fields = %#v, %v", got, err)
	}
	if _, err := recordEmailFields(dt, []string{"secret"}); err == nil {
		t.Fatal("hidden field was accepted")
	}
}

func TestMaskEmailRecipientKeepsOnlyFirstTwoLocalPartCharacters(t *testing.T) {
	if got := maskEmailRecipient("asenasamson@gmail.com"); got != "as***@gmail.com" {
		t.Fatalf("masked email = %q", got)
	}
}
