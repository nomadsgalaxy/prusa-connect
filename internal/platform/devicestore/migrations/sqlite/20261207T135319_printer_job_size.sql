-- The printed file's length in bytes, as the machine reported it with the path,
-- frozen with the rest of the row. With the shown name it names the file. It is
-- zero for a machine that reports none and for a row written before it.
ALTER TABLE printer_job ADD COLUMN size INTEGER NOT NULL DEFAULT 0;
