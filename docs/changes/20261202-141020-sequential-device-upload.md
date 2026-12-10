### Added

- [sdk] `connectorapi.VerbFileUploadSequential` is the key `core.feature.file_upload_sequential`, which a driver declares when it reads a file once, from its first byte, after making room for it. A second open of such a file fails the transfer, and `connectorapitest.SequentialContent` counts the opens in a driver's tests.
- `PUT /api/v1/devices/{device_id}/files/content` sends the request body straight to a printer whose driver declares `core.feature.file_upload_sequential`, and stores no copy on the server. It takes `operate` on the printer and `write_storage` on the storage kind, and a request without a `Content-Length` is refused with `core.validation/LENGTH_REQUIRED`.
- In `make demo`, the `echo` printer lists a storage held in memory and takes a file straight from the browser, with no copy on the server. A device on the `echo` connector reports its files to the connector's `/files` route and fetches a file it is sent from `/content`, once and from its first byte.
- With "keep" off, the printer page sends a file straight to a printer whose driver reads it once. It checks the name on the printer before the first byte goes.

### Changed

- [sdk] A file sent straight to a printer is a transfer with no storage and no source, in `GET /api/v1/devices/{device_id}/transfers`, in the `com.prusa.connect.device.transfer.started` event and in `event.TransferStarted`. A reader that took both as always set sees them empty.
- [sdk] On a file sent straight to a printer, a module's `device-upload-action` entry runs once the file has landed, and not when the send fails.

### Fixed

- [sdk] A module driver whose file the host cannot open or read now gets an error from `driver.content` at once. Before, its read waited until the transfer's deadline.
- A storage upload or an offline update bundle that the server refuses before it reads the body no longer keeps the connection open when the client stops sending. The server now closes such a connection after one minute with no byte.
- `POST /api/v1/devices/{device_id}/files`, `PUT /api/v1/devices/{device_id}/files/content` and `POST /api/v1/devices/{device_id}/print` with a `storage` refuse a `path` that starts or ends in white space, ends in a slash or a dot, or holds a control character. Such a request gets `core.validation/REQUEST_INVALID`, since a printer could store the file under a different name from the one the transfer and the answer reported.
- The printer page asks before it closes while a firmware file that it will flash is still on its way to the printer. Before, it closed without asking, and the file landed but was never flashed.
- The printer page now says why a dropped file was not sent when the server refused it, for example a file that is not a print file.
