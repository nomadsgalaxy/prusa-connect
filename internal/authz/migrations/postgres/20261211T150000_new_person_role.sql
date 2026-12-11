-- The role a person who signs in for the first time gets on the org's default
-- group. Empty gives none, which is what an existing install keeps. It sits on
-- the default row because it only means something while there is a default:
-- choosing another group keeps it, and clearing the default drops it.
ALTER TABLE authz_device_group_default ADD COLUMN new_person_role TEXT NOT NULL DEFAULT '';
