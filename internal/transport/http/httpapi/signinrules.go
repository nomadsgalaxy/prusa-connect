package httpapi

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/prusa3d/prusa-connect/internal/authz"
)

const (
	signInRulesPath  = "/api/v1/sign-in-rules"
	signInRulePath   = "/api/v1/sign-in-rules/{rule_id}"
	signInReviewPath = "/api/v1/sign-in-rules/{rule_id}/reviews/{principal}"
)

// signInRulesNote says what a rule is, once, so every operation reads alike.
const signInRulesNote = "A sign-in rule gives people in a group at the identity provider a role here: " +
	"viewer, operator or manager on a printer group, or admin on the org. The groups are read from the " +
	"claim core.auth.groups_claim names at every sign-in, and each sign-in adds the roles of the rules a " +
	"person now matches and removes the ones they no longer match. A rule with no provider group is the " +
	"catch-all: it matches a person no other rule matches. A rule that is not automatic waits for an " +
	"admin to approve each person. A role an admin gave is never removed by a rule. Every operation " +
	"takes the admin role on the org."

// SignInRule is one rule on the wire.
type SignInRule struct {
	ID string `json:"id" doc:"The rule's identity." example:"5f3a1c9e-2b7d-4e8a-9c6f-1d2e3f4a5b6c"`
	//nolint:lll // the huma tag is one field's whole contract and does not wrap.
	IDPGroup string `json:"idp_group" maxLength:"256" doc:"The group at the identity provider, compared without case. Empty is the catch-all, for a person no other rule matches." example:"farm-admins"`
	//nolint:lll // the huma tag is one field's whole contract and does not wrap.
	DeviceGroup string `json:"device_group" maxLength:"63" doc:"The printer group the role is on, by id. Empty for admin, which is on the org." example:"0b9c8d2e-4f1a-4c3b-9e7d-5a6f8b2c1d0e"`
	Role        string `json:"role"                        doc:"The role the rule gives."                                                       example:"operator"                             enum:"viewer,operator,manager,admin"`
	//nolint:lll // the huma tag is one field's whole contract and does not wrap.
	Auto bool `json:"auto" doc:"Whether a match gives the role at the next sign-in. Off, an admin approves each person first." example:"false"`
}

// SignInReview is one person's standing on a rule that waits for an admin.
type SignInReview struct {
	Principal string `json:"principal" doc:"The person, by user id."                                                                                   example:"nora"`
	RuleID    string `json:"rule_id"   doc:"The rule they match."                                                                                      example:"5f3a1c9e-2b7d-4e8a-9c6f-1d2e3f4a5b6c"`
	State     string `json:"state"     doc:"pending waits for an admin; approved gives the role; rejected gives nothing while they stay in the group." example:"pending"                              enum:"pending,approved,rejected"`
}

type listSignInRulesOutput struct {
	Body struct {
		//nolint:lll // the huma tag is one field's whole contract and does not wrap.
		GroupsClaim string `json:"groups_claim" doc:"The claim sign-ins read groups from. Empty means sign-ins read no groups, so no rule applies." example:"groups"`
		//nolint:lll // the huma tag is one field's whole contract and does not wrap.
		GroupsFromLDAP bool           `json:"groups_from_ldap" doc:"Whether sign-ins also read groups from an LDAP directory. With no claim and no directory, no rule applies." example:"false"`
		Items          []SignInRule   `json:"items"        doc:"The rules, by provider group, the catch-all last."`
		Reviews        []SignInReview `json:"reviews"      doc:"Every person matched by a rule that is not automatic, or was approved before it became automatic."`
	}
}

// signInRuleBody is what a new rule needs.
type signInRuleBody struct {
	//nolint:lll // the huma tag is one field's whole contract and does not wrap.
	IDPGroup    string `json:"idp_group"              maxLength:"256" doc:"The group at the identity provider. Empty is the catch-all."`
	DeviceGroup string `json:"device_group,omitempty" maxLength:"63"  doc:"The printer group, by id. Required unless the role is admin."`
	Role        string `json:"role"                                   doc:"The role the rule gives."                                     enum:"viewer,operator,manager,admin"`
	Auto        bool   `json:"auto,omitempty"                         doc:"Give the role at once instead of waiting for an admin."`
}

type createSignInRuleInput struct {
	Body signInRuleBody
}

type signInRuleOutput struct {
	Status int
	Body   SignInRule
}

// SignInRuleRef is the rule a path names. It is exported because Huma binds
// parameters by reflection and cannot write into an unexported embedded field.
type SignInRuleRef struct {
	RuleID string `path:"rule_id" maxLength:"63" doc:"The rule's id, as the listing reports it." example:"5f3a1c9e-2b7d-4e8a-9c6f-1d2e3f4a5b6c"`
}

type setSignInRuleInput struct {
	SignInRuleRef

	Body struct {
		Auto bool `json:"auto" doc:"Give the role at once instead of waiting for an admin."`
	}
}

type deleteSignInRuleInput struct {
	SignInRuleRef
}

type reviewSignInMatchInput struct {
	SignInRuleRef

	Principal string `path:"principal" maxLength:"255" doc:"The person, by user id." example:"nora"`

	Body struct {
		Approve bool `json:"approve" doc:"true gives the person the role; false rejects them and removes a role the rule gave."`
	}
}

// registerSignInRules publishes the sign-in group rules.
func registerSignInRules(api huma.API, store GrantStore, claim string, fromLDAP bool) {
	register(api, huma.Operation{
		OperationID: "list-sign-in-rules",
		Method:      http.MethodGet,
		Path:        signInRulesPath,
		Summary:     "The sign-in group rules",
		Description: "Every rule, and every person a rule that is not automatic matched." + paragraphBreak +
			signInRulesNote,
		Tags:   []string{"sign-in-rules"},
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden},
	}, func(ctx context.Context, _ *struct{}) (*listSignInRulesOutput, error) {
		who, err := caller(ctx)
		if err != nil {
			return nil, err
		}

		rules, reviews, err := store.SignInRules(ctx, who)
		if err != nil {
			return nil, err
		}

		out := &listSignInRulesOutput{}
		out.Body.GroupsClaim = claim
		out.Body.GroupsFromLDAP = fromLDAP
		out.Body.Items = make([]SignInRule, 0, len(rules))
		out.Body.Reviews = make([]SignInReview, 0, len(reviews))

		for _, rule := range rules {
			out.Body.Items = append(out.Body.Items, signInRuleOf(rule))
		}

		for _, review := range reviews {
			out.Body.Reviews = append(out.Body.Reviews, SignInReview(review))
		}

		return out, nil
	})

	register(api, huma.Operation{
		OperationID:   "create-sign-in-rule",
		Method:        http.MethodPost,
		Path:          signInRulesPath,
		Summary:       "Add a sign-in group rule",
		Description:   "Writes a rule and answers it. It applies from each person's next sign-in." + paragraphBreak + signInRulesNote,
		Tags:          []string{"sign-in-rules"},
		DefaultStatus: http.StatusCreated,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusUnprocessableEntity,
		},
	}, func(ctx context.Context, in *createSignInRuleInput) (*signInRuleOutput, error) {
		who, err := caller(ctx)
		if err != nil {
			return nil, err
		}

		rule, err := store.CreateSignInRule(ctx, who, authz.SignInRule{
			IDPGroup: in.Body.IDPGroup, DeviceGroup: in.Body.DeviceGroup,
			Role: authz.Relation(in.Body.Role), Auto: in.Body.Auto,
		})
		if err != nil {
			return nil, err
		}

		return &signInRuleOutput{Status: http.StatusCreated, Body: signInRuleOf(rule)}, nil
	})

	registerSignInRuleChanges(api, store)
}

// registerSignInRuleChanges publishes the writes on one rule and one review.
func registerSignInRuleChanges(api huma.API, store GrantStore) {
	register(api, huma.Operation{
		OperationID: "set-sign-in-rule",
		Method:      http.MethodPatch,
		Path:        signInRulePath,
		Summary:     "Make a sign-in group rule automatic or reviewed",
		Description: "Turns giving the role at once on or off. People already approved keep the role either way." +
			paragraphBreak + signInRulesNote,
		Tags:          []string{"sign-in-rules"},
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, func(ctx context.Context, in *setSignInRuleInput) (*noContentOutput, error) {
		who, err := caller(ctx)
		if err != nil {
			return nil, err
		}

		if err = store.SetSignInRuleAuto(ctx, who, in.RuleID, in.Body.Auto); err != nil {
			return nil, err
		}

		return &noContentOutput{Status: http.StatusNoContent}, nil
	})

	register(api, huma.Operation{
		OperationID: "delete-sign-in-rule",
		Method:      http.MethodDelete,
		Path:        signInRulePath,
		Summary:     "Delete a sign-in group rule",
		Description: "Removes the rule and every role it gave. A role another rule gives the " +
			"same way stays until the person next signs in." + paragraphBreak + signInRulesNote,
		Tags:          []string{"sign-in-rules"},
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, func(ctx context.Context, in *deleteSignInRuleInput) (*noContentOutput, error) {
		who, err := caller(ctx)
		if err != nil {
			return nil, err
		}

		if err = store.DeleteSignInRule(ctx, who, in.RuleID); err != nil {
			return nil, err
		}

		return &noContentOutput{Status: http.StatusNoContent}, nil
	})

	register(api, huma.Operation{
		OperationID: "review-sign-in-match",
		Method:      http.MethodPut,
		Path:        signInReviewPath,
		Summary:     "Approve or reject a person a sign-in group rule matched",
		Description: "An approval gives the person the rule's role now. A rejection gives nothing, removes " +
			"a role the rule gave, and holds while the person stays in the group. Rejecting a person already " +
			"approved revokes them." + paragraphBreak + signInRulesNote,
		Tags:          []string{"sign-in-rules"},
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, func(ctx context.Context, in *reviewSignInMatchInput) (*noContentOutput, error) {
		who, err := caller(ctx)
		if err != nil {
			return nil, err
		}

		if err = store.ReviewSignInMatch(ctx, who, in.Principal, in.RuleID, in.Body.Approve); err != nil {
			return nil, err
		}

		return &noContentOutput{Status: http.StatusNoContent}, nil
	})
}

func signInRuleOf(rule authz.SignInRule) SignInRule {
	return SignInRule{
		ID: rule.ID, IDPGroup: rule.IDPGroup, DeviceGroup: rule.DeviceGroup, Role: rule.Role.String(), Auto: rule.Auto,
	}
}
