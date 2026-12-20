package workflow

import "github.com/senumi-systems/undakit-engine/internal/policy"

func testActionGrant() policy.Grant {
	return policy.Grant{Resource: "workflow.action.test", Operation: "submit"}
}
