-- Sign-in group rules: a group the identity provider puts a person in gives
-- them a role here. An empty idp_group is the catch-all, for a person no other
-- rule matches. group_id is the printer group, and empty for admin, which is
-- on the org. auto is 1 when a match applies at once and 0 when an admin
-- reviews each person first.
CREATE TABLE authz_idp_rule (
    rule_id   TEXT    NOT NULL PRIMARY KEY,
    idp_group TEXT    NOT NULL,
    group_id  TEXT    NOT NULL,
    role      TEXT    NOT NULL,
    auto      INTEGER NOT NULL DEFAULT 0
);

-- One person's standing on a rule they match: pending, approved or rejected.
-- The row goes when they stop matching, so matching again asks again.
CREATE TABLE authz_idp_review (
    principal TEXT NOT NULL,
    rule_id   TEXT NOT NULL,
    state     TEXT NOT NULL,
    PRIMARY KEY (principal, rule_id)
);

-- Every grant a rule wrote, so a sync takes back only those. A role an admin
-- gave by hand is never here. The subject is always a user.
CREATE TABLE authz_idp_grant (
    object_type TEXT NOT NULL,
    object_id   TEXT NOT NULL,
    relation    TEXT NOT NULL,
    subject_id  TEXT NOT NULL,
    PRIMARY KEY (subject_id, object_type, object_id, relation)
);

CREATE INDEX authz_idp_grant_by_object ON authz_idp_grant (object_type, object_id, relation);
