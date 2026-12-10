-- The device group directory: which printer groups exist and the name a person
-- gave each one. The group itself is the object device_group in authz_tuple,
-- where its org edge, its grants and its devices are written. This table holds
-- only what a tuple cannot: the name, which a person may change without the id
-- the grants are written on changing with it.
CREATE TABLE authz_device_group (
    group_id TEXT NOT NULL PRIMARY KEY,
    name     TEXT NOT NULL,
    -- The list orders by this and not by name, for the reason authz_device
    -- does: the two engines compare TEXT differently.
    sort_key TEXT COLLATE BINARY NOT NULL
);

CREATE INDEX authz_device_group_by_sort_key ON authz_device_group (sort_key, group_id);

-- The group a printer joins when it is registered for the first time, and the
-- one a printer falls back to when a delete leaves it in no group. One per
-- org, and the reference keeps the group from being deleted while it is the
-- default: another group has to be chosen first.
CREATE TABLE authz_device_group_default (
    org_id   TEXT NOT NULL PRIMARY KEY,
    group_id TEXT NOT NULL REFERENCES authz_device_group (group_id)
);
