-- The group a person who signs in for the first time joins, beside the role
-- they get on the org's default printer group. Empty joins none, which is what
-- an existing install keeps. Like the role, it sits on the default row.
ALTER TABLE authz_device_group_default ADD COLUMN new_person_group TEXT NOT NULL DEFAULT '';
