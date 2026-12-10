### Fixed

- [sdk] A module driver whose file the host cannot open or read now gets an error from `driver.content` at once. Before, its read waited until the transfer's deadline.
