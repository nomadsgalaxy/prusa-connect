package httpapi

// groupExamples are the worked examples for the printer groups and the
// sign-in group rules. They are in this file because examples.go is at the
// length limit this project holds a source file to.
func groupExamples() map[string]operationExample {
	return map[string]operationExample{
		"list-device-groups": {Response: map[string]any{"items": []DeviceGroup{
			{
				ID: exampleGroupID, Name: exampleGroupName, Devices: []string{examplePrinterID},
				Administer: true, Default: true, Manage: true,
			},
		}}},

		"create-device-group": {
			Status:  createdCode,
			Request: groupNameBody{Name: exampleGroupName},
			Response: DeviceGroup{
				ID: exampleGroupID, Name: exampleGroupName, Devices: []string{}, Administer: true, Manage: true,
			},
		},

		"list-sign-in-rules": {Response: map[string]any{
			"groups_claim":     "groups",
			"groups_from_ldap": false,
			"items": []SignInRule{
				{ID: exampleRuleID, IDPGroup: "farm-operators", DeviceGroup: exampleGroupID, Role: "operator"},
				{ID: exampleCatchAllID, DeviceGroup: exampleGroupID, Role: "viewer", Auto: true},
			},
			"reviews": []SignInReview{{Principal: "nora", RuleID: exampleRuleID, State: "pending"}},
		}},

		"create-sign-in-rule": {
			Status:  createdCode,
			Request: signInRuleBody{IDPGroup: "farm-operators", DeviceGroup: exampleGroupID, Role: "operator"},
			Response: SignInRule{
				ID: exampleRuleID, IDPGroup: "farm-operators", DeviceGroup: exampleGroupID, Role: "operator",
			},
		},
	}
}
