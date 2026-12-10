### Fixed

- [sdk] A module driver whose file the host cannot open or read now gets an error from `driver.content` at once. Before, its read waited until the transfer's deadline.
- A storage upload or an offline update bundle that the server refuses before it reads the body no longer keeps the connection open when the client stops sending. The server now closes such a connection after one minute with no byte.
