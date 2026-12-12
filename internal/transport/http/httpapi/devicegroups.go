package httpapi

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"

	"github.com/prusa3d/prusa-connect/internal/authz"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpfault"
)

const (
	deviceGroupsPath = "/api/v1/device-groups"
	deviceGroupPath  = "/api/v1/device-groups/{group_id}"
	defaultGroupPath = "/api/v1/device-groups/{group_id}/default"

	// maxGroupNameLength is the longest name a group takes, in characters.
	maxGroupNameLength = 64
)

// DeviceGroup is one printer group on the wire.
type DeviceGroup struct {
	ID      string   `json:"id"      doc:"The group's identity. It is the id the grants are written on, as device_group:<id>, and it does not change when the group is renamed." example:"0b9c8d2e-4f1a-4c3b-9e7d-5a6f8b2c1d0e"`
	Name    string   `json:"name"    doc:"What a person called the group."                                                                                                       example:"Showroom"`
	Devices []string `json:"devices" doc:"The printers in the group the caller may see, by device id. A printer the caller is blocked on is left out, administrator or not."`
	//nolint:lll // the huma tag is one field's whole contract and does not wrap.
	Administer bool `json:"administer" doc:"Whether the caller administers the group: writes its roles and puts printers in it. The admin of the group's org and a manager of the group do. Creating, renaming and deleting a group takes the org admin."`
	//nolint:lll // the huma tag is one field's whole contract and does not wrap.
	Default bool `json:"default" doc:"Whether this is the org's default group: a printer registered for the first time joins it, and deleting another group moves the printers that delete leaves in no group into it."`
	//nolint:lll // the huma tag is one field's whole contract and does not wrap.
	Manage bool `json:"manage" doc:"Whether the caller is the admin of the group's org, who alone renames the group, deletes it and chooses the default."`
	//nolint:lll // the huma tag is one field's whole contract and does not wrap.
	NewPersonRole string `json:"new_person_role" enum:"none,viewer,operator,manager" doc:"The role a person signing in for the first time gets on this group while it is the default. none gives no role. It is given once, so a role an admin later takes away stays away."`
	//nolint:lll // the huma tag is one field's whole contract and does not wrap.
	NewPersonGroup string `json:"new_person_group" doc:"The group a person signing in for the first time joins while this is the default, beside the role. Empty joins none. Joining is done once, like the role."`
}

// groupNameBody is what a create and a rename accept.
type groupNameBody struct {
	Name string `json:"name" doc:"What to call the group. Spaces at either end are dropped." maxLength:"64" minLength:"1" example:"Showroom"`
}

// GroupRef is the group a path names. It is exported because Huma binds
// parameters by reflection and cannot write into an unexported embedded field.
type GroupRef struct {
	GroupID string `path:"group_id" doc:"The group's id, as the listing reports it." maxLength:"63" example:"0b9c8d2e-4f1a-4c3b-9e7d-5a6f8b2c1d0e"`
}

type listDeviceGroupsOutput struct {
	Body struct {
		Items []DeviceGroup `json:"items" doc:"The groups, in name order."`
	}
}

type createDeviceGroupInput struct {
	Body groupNameBody
}

type deviceGroupOutput struct {
	Status int
	Body   DeviceGroup
}

type renameDeviceGroupInput struct {
	GroupRef

	Body groupNameBody
}

type deleteDeviceGroupInput struct {
	GroupRef
}

// groupMembership says how a printer goes into a group, once, so the four
// operations describe it in the same words.
const groupMembership = "A printer goes into a group as one grant on the printer: write-grant on " +
	"device/<device_id> with relation group and subject device_group:<id>. Withdrawing that grant " +
	"takes it out. Doing either takes administering both the printer and the group, and a printer " +
	"joins only a group of an org it is already in."

// registerDeviceGroups publishes the printer groups: named sets of printers a
// role is granted on once. The grants themselves are the grant surface's, on
// device_group/<id>, and so is a printer's place in a group.
func registerDeviceGroups(api huma.API, store GrantStore) {
	registerListDeviceGroups(api, store)
	registerCreateDeviceGroup(api, store)
	registerRenameDeviceGroup(api, store)
	registerDeleteDeviceGroup(api, store)
	registerSetDefaultDeviceGroup(api, store)
	registerClearDefaultDeviceGroup(api, store)
}

func registerListDeviceGroups(api huma.API, store GrantStore) {
	register(api, huma.Operation{
		OperationID: "list-device-groups",
		Method:      http.MethodGet,
		Path:        deviceGroupsPath,
		Summary:     "The printer groups the caller may see",
		Description: "Every printer group the caller administers, an empty one included, and every " +
			"other group the caller may see a printer in. Each lists only the printers the caller may " +
			"see. The list is in name order, ignoring case." + paragraphBreak + groupMembership,
		Tags:   []string{"device-groups"},
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden},
	}, func(ctx context.Context, _ *struct{}) (*listDeviceGroupsOutput, error) {
		who, err := caller(ctx)
		if err != nil {
			return nil, err
		}

		groups, err := store.DeviceGroups(ctx, who)
		if err != nil {
			return nil, err
		}

		out := &listDeviceGroupsOutput{}
		out.Body.Items = make([]DeviceGroup, 0, len(groups))

		for _, group := range groups {
			out.Body.Items = append(out.Body.Items, deviceGroupOf(group))
		}

		return out, nil
	})
}

func registerCreateDeviceGroup(api huma.API, store GrantStore) {
	register(api, huma.Operation{
		OperationID: "create-device-group",
		Method:      http.MethodPost,
		Path:        deviceGroupsPath,
		Summary:     "Create a printer group",
		Description: "Makes an empty printer group in this server's org and answers it. It takes the " +
			"admin role on the org. A role written on the group afterwards, through write-grant on " +
			"device_group/<id>, reaches every printer in it, including one put in later. A block " +
			"on one printer still keeps a person off it." + paragraphBreak + groupMembership,
		Tags:          []string{"device-groups"},
		DefaultStatus: http.StatusCreated,
		Errors:        []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *createDeviceGroupInput) (*deviceGroupOutput, error) {
		who, err := caller(ctx)
		if err != nil {
			return nil, err
		}

		name, err := groupName(in.Body.Name)
		if err != nil {
			return nil, err
		}

		group, err := store.CreateDeviceGroup(ctx, who, name)
		if err != nil {
			return nil, err
		}

		return &deviceGroupOutput{Status: http.StatusCreated, Body: deviceGroupOf(group)}, nil
	})
}

func registerRenameDeviceGroup(api huma.API, store GrantStore) {
	register(api, huma.Operation{
		OperationID: "rename-device-group",
		Method:      http.MethodPut,
		Path:        deviceGroupPath,
		Summary:     "Rename a printer group",
		Description: "Changes the name the group is shown by. The id, and every grant written on it, " +
			"stay as they are. It takes the admin role on the group's org. A group that does not " +
			"exist is refused in the words a group the caller may not change is.",
		Tags:          []string{"device-groups"},
		DefaultStatus: http.StatusNoContent,
		Errors: []int{
			http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusUnprocessableEntity,
		},
	}, func(ctx context.Context, in *renameDeviceGroupInput) (*noContentOutput, error) {
		who, err := caller(ctx)
		if err != nil {
			return nil, err
		}

		name, err := groupName(in.Body.Name)
		if err != nil {
			return nil, err
		}

		if err = store.RenameDeviceGroup(ctx, who, in.GroupID, name); err != nil {
			return nil, err
		}

		return &noContentOutput{Status: http.StatusNoContent}, nil
	})
}

func registerDeleteDeviceGroup(api huma.API, store GrantStore) {
	register(api, huma.Operation{
		OperationID: "delete-device-group",
		Method:      http.MethodDelete,
		Path:        deviceGroupPath,
		Summary:     "Delete a printer group",
		Description: "Removes the group with every grant written on it and every printer's place in " +
			"it, in one change. The printers stay, and so does every grant written on a printer " +
			"itself. Anybody who reached a printer only through the group loses it. It takes the " +
			"admin role on the group's org, and it is refused if it would take access from somebody " +
			"the caller does not outrank on a printer the group reached. A printer the delete leaves " +
			"in no group joins the org's default group, and the default itself is refused with 409 " +
			"until another group is the default.",
		Tags:          []string{"device-groups"},
		DefaultStatus: http.StatusNoContent,
		Errors: []int{
			http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusConflict,
		},
	}, func(ctx context.Context, in *deleteDeviceGroupInput) (*noContentOutput, error) {
		who, err := caller(ctx)
		if err != nil {
			return nil, err
		}

		if err = store.DeleteDeviceGroup(ctx, who, in.GroupID); err != nil {
			return nil, err
		}

		return &noContentOutput{Status: http.StatusNoContent}, nil
	})
}

// groupName is the name as it is stored: trimmed, and refused when nothing is
// left or when it is longer than a page shows.
func groupName(sent string) (string, error) {
	name := strings.TrimSpace(sent)

	if name == "" || utf8.RuneCountInString(name) > maxGroupNameLength {
		return "", httpfault.RequestInvalid("body.name",
			"between 1 and 64 characters", "a group needs a name a person can read")
	}

	return name, nil
}

// deviceGroupOf renders a group with its printer list never null.
func deviceGroupOf(group authz.DeviceGroup) DeviceGroup {
	devices := group.Devices
	if devices == nil {
		devices = []string{}
	}

	return DeviceGroup{
		ID: group.ID, Name: group.Name, Devices: devices, Administer: group.Administer, Default: group.Default,
		Manage: group.Manage, NewPersonRole: newPersonRoleOf(group.NewPersonRole), NewPersonGroup: group.NewPersonGroup,
	}
}

// noNewPersonRole is how the wire spells the store's empty role.
const noNewPersonRole = "none"

func newPersonRoleOf(role authz.Relation) string {
	if role == "" {
		return noNewPersonRole
	}

	return role.String()
}

type setDefaultDeviceGroupInput struct {
	GroupRef

	Body *defaultGroupBody
}

// defaultGroupBody is optional: choosing a default moves no printer unless the
// body says to.
type defaultGroupBody struct {
	//nolint:lll // the huma tag is one field's whole contract and does not wrap.
	AdoptUngrouped bool `json:"adopt_ungrouped,omitempty" doc:"Also put every printer of the org that is in no group into this group now. It gives the group's roles on those printers, so it is off unless asked for."`
	//nolint:lll // the huma tag is one field's whole contract and does not wrap.
	NewPersonRole string `json:"new_person_role,omitempty" enum:"none,viewer,operator,manager" doc:"The role a person signing in for the first time gets on this group. none gives no role, and leaving it out keeps the role that is set. People who signed in before are not changed."`
	//nolint:lll // the huma tag is one field's whole contract and does not wrap.
	NewPersonGroup *string `json:"new_person_group,omitempty" maxLength:"128" doc:"The group, by id, a person signing in for the first time joins, so they get what the group holds, such as storage a printer group can't grant. An empty string joins none, and leaving it out keeps the group that is set. People who signed in before are not changed."`
}

type clearDefaultDeviceGroupInput struct {
	GroupRef
}

func registerSetDefaultDeviceGroup(api huma.API, store GrantStore) {
	register(api, huma.Operation{
		OperationID: "set-default-device-group",
		Method:      http.MethodPut,
		Path:        defaultGroupPath,
		Summary:     "Make a printer group the default",
		Description: "Makes this group the org's default. A printer registered for the first time joins " +
			"it, and deleting another group moves each printer that delete leaves in no group into it. " +
			"A printer the server already has is not moved, unless the body sets adopt_ungrouped: then " +
			"every printer of the org that is in no group joins it now. With new_person_role, a person " +
			"signing in for the first time gets that role on it, and with new_person_group they also join " +
			"that group. The default group cannot be " +
			"deleted until another group is the default. It takes the admin role on the group's org.",
		Tags:          []string{"device-groups"},
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, func(ctx context.Context, in *setDefaultDeviceGroupInput) (*noContentOutput, error) {
		who, err := caller(ctx)
		if err != nil {
			return nil, err
		}

		adopt := in.Body != nil && in.Body.AdoptUngrouped

		if err = store.SetDefaultDeviceGroup(ctx, who, in.GroupID, adopt); err != nil {
			return nil, err
		}

		if in.Body != nil && in.Body.NewPersonRole != "" {
			role := authz.Relation(in.Body.NewPersonRole)
			if in.Body.NewPersonRole == noNewPersonRole {
				role = ""
			}

			if err = store.SetNewPersonRole(ctx, who, in.GroupID, role); err != nil {
				return nil, err
			}
		}

		if in.Body != nil && in.Body.NewPersonGroup != nil {
			if err = store.SetNewPersonGroup(ctx, who, in.GroupID, *in.Body.NewPersonGroup); err != nil {
				return nil, err
			}
		}

		return &noContentOutput{Status: http.StatusNoContent}, nil
	})
}

func registerClearDefaultDeviceGroup(api huma.API, store GrantStore) {
	register(api, huma.Operation{
		OperationID: "clear-default-device-group",
		Method:      http.MethodDelete,
		Path:        defaultGroupPath,
		Summary:     "Stop a printer group being the default",
		Description: "Leaves the org with no default group, if this group is the default, and does " +
			"nothing otherwise. New printers then join no group, and a delete leaves its printers in " +
			"none. It takes the admin role on the org.",
		Tags:          []string{"device-groups"},
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, func(ctx context.Context, in *clearDefaultDeviceGroupInput) (*noContentOutput, error) {
		who, err := caller(ctx)
		if err != nil {
			return nil, err
		}

		if err = store.ClearDefaultDeviceGroup(ctx, who, in.GroupID); err != nil {
			return nil, err
		}

		return &noContentOutput{Status: http.StatusNoContent}, nil
	})
}
