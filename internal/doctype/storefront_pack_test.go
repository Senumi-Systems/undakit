package doctype

import "testing"

func TestSmallBusinessStorefrontDocTypesExposeOnlyPublishedCustomerFields(t *testing.T) {
	docTypes, err := ParseDirectory("../../config/v0/small-business/doctypes")
	if err != nil {
		t.Fatal(err)
	}
	byName := make(map[string]*DocType, len(docTypes))
	for _, docType := range docTypes {
		byName[docType.Name] = docType
	}
	for _, name := range []string{"Storefront Settings", "Storefront Product", "Customer Flow"} {
		docType := byName[name]
		if docType == nil {
			t.Fatalf("missing %q DocType", name)
		}
		if err := docType.ValidatePublicAccess(); err != nil {
			t.Errorf("%s public access: %v", name, err)
		}
		if docType.PublicAccess == nil || !docType.PublicAccess.Enabled || !docType.PublicAccess.List {
			t.Errorf("%s should expose a public list", name)
		}
		foundPublishedFilter := false
		for _, filter := range docType.PublicAccess.Filters {
			if filter.Field == "status" && filter.Op == "equals" && filter.Value == "published" {
				foundPublishedFilter = true
			}
		}
		if !foundPublishedFilter {
			t.Errorf("%s public list must be filtered to published records", name)
		}
	}
	settings := byName["Storefront Settings"]
	for _, field := range []string{"business_name", "logo", "hero_eyebrow", "hero_title", "hero_description", "hero_action"} {
		if settings.GetField(field) == nil || !settings.PublicFieldSet()[field] {
			t.Errorf("Storefront Settings must define and expose %q", field)
		}
	}
}
