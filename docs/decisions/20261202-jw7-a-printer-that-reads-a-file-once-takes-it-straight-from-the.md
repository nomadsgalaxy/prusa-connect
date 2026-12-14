---
title: "ADR-20261202-jw7: a printer that reads a file once takes it straight from the request"
description: "A driver that reads a file once, from its first byte, declares core.feature.file_upload_sequential, and a browser then sends it a file as the request body, with no copy stored on the server."
date: 2026-12-02
status: proposed
supersedes: []
amends: [ADR-20261124-3wt, ADR-20260826-ezr, ADR-20261123-sat, ADR-20261118-5q2, ADR-20261113-4ds]
tags:
  - adr
  - connector
  - transfers
---
# ADR-20261202-jw7: a printer that reads a file once takes it straight from the request

<!-- nav:related -->
> [!NOTE]
> Index: [decisions](README.md) | Amends [ADR-20261124-3wt](20261124-3wt-a-storage-upload-takes-the-bound-an-operator-sets-and-an.md), [ADR-20260826-ezr](20260826-ezr-the-file-vocabulary-is-dialect-neutral.md), [ADR-20261123-sat](20261123-sat-a-printer-driver-may-run-in-a-module-process-and-the-host.md), [ADR-20261118-5q2](20261118-5q2-a-module-adds-to-a-printer-s-file-menu-and-to-the-question.md), [ADR-20261113-4ds](20261113-4ds-storage-refuses-a-taken-name-and-a-file-that-is-not-a-print.md) | Builds on [ADR-20261023-sns](20261023-sns-a-module-lists-a-storage-and-owns-one-the-core-prints-from.md) | Reads with [ADR-20261120-xys](20261120-xys-a-module-route-may-take-no-caller-or-a-large-body-written.md)

A file a person sends to a printer is stored on a storage of this server
first. The transfer then reads it from there in ranges. A Buddy printer asks
for ranges and asks again, so it needs that stored copy. ADR-20261023-sns
rejects streaming a module's file to a printer for that reason: the core's
transfer reads a stored file.

Some devices read a file once, from its first byte to its last. One kind is a
printer whose server runs on the printer itself, a resident printer in
`Dialect.Resident`. Another kind takes a file as one HTTP upload, such as
Moonraker's `/server/files/upload`. For both, the stored copy costs disk space
and time, and the device gains nothing from it.

This record lets such a driver say that it reads a file once. A browser then
sends the file to that printer as the body of one request, and the server
stores no copy. For that one kind of driver, the transfer reads the request
and not a stored file. The reason ADR-20261023-sns gives, a printer that asks
for a range again, does not hold for a driver that reads a file once. A module
still sends stored files (rule 16).

## rules

### the driver

1. A driver declares `core.feature.file_upload_sequential` beside
   `core.feature.file_upload` when its `Transfers.Send` reads the `Content`
   once, from offset 0 to its end, in order.
2. Such a driver first makes room for `Size` bytes on the device. When it
   cannot, it refuses with `ErrTransferRefused` and the device's reason, and
   it never opens the content. Such a refusal comes before any of the request
   is read, apart from the head that rule 13 checks on a file under a print
   name. The rest of the body is then drained as rule 13 drains it.
3. A read that fails ends the transfer, and the driver leaves no part of the
   file on the device.
4. The host may give such a driver a content that can be read once, from
   offset 0. Any other open fails the transfer. In the host's process it
   returns `ErrContentSequential`. A driver without the key never gets such a
   content.
5. A driver that returns before it has read the whole content did not land the
   file, and the host fails the transfer.
6. The host does not mint the key through `profile.HostMinted`. Buddy firmware
   never reads a file once, so its profiles do not carry the key. A driver that
   ships profiles and declares the key names it in its own profiles. A driver
   with no profiles keeps its whole baseline.
7. A module driver gets the key and the content over the plugin wire, which
   this record does not change. Its `driver.content` reads the content forward
   from offset 0, and a second open fails at its first read. So the resumed
   upload of ADR-20261123-sat rule 8 does not apply to such a content.

Rule 6 amends ADR-20260826-ezr rule 4 for this one key. Rule 7 amends
ADR-20261123-sat rule 8 for a content that can be read once.

A module driver may declare the key, as a driver built into this server may.
ADR-20261120-xys rejects a module route that reads its body from a stream for
two reasons. The call would stay open for minutes and count against the
module's breaker, and a module that prints or keeps the file writes it to a
disk anyway. A driver has no breaker, since its device is often off, and
`driver.content` already streams a stored file to a module driver. A driver
that reads a file once writes it to the device, where it lands. So neither
reason holds for a driver.

### the route

8. `PUT /api/v1/devices/{device_id}/files/content?path=…` takes the file as the
   request body and sends it to the printer. Nothing is written to a storage of
   this server.
9. The request states its length in `Content-Length`. A request with no stated
   length is refused with `LENGTH_REQUIRED` (411) before the body is read.
10. A length over `core.api.max_upload_size` is refused with
    `UPLOAD_TOO_LARGE` before the body is read.
11. The route takes `operate` on the printer and `write_storage` on the
    storage kind, although it writes no storage. A new file sent through a
    storage needs `write_storage` to be written there and `operate` to be
    sent. So nobody puts a file on a printer here who cannot do it through a
    storage.
12. A printer without the key is refused with `CAPABILITY_NOT_SUPPORTED`
    before the body is read.
13. A file under a print name, as ADR-20261113-4ds names one (`.gcode`,
    `.bgcode`, `.gco`, `.g`), is checked as its rule 5 checks a temporary copy.
    The host reads its first 4 KiB and refuses a head that is not G-code with
    `NOT_A_PRINT_FILE`. The refusal comes before the printer is asked
    anything, as ADR-20261113-4ds rule 6 asks of a stored file. The driver
    then reads that head first, so the printer gets every byte. A name the
    printer holds is refused with `FILE_NAME_TAKEN`, with no more of the body
    read than that head. `replace` and `keep_both` answer it as they do for
    `POST /api/v1/devices/{device_id}/files`. After either refusal, and after
    a printer with no room (rule 2), the rest of the body is drained as
    ADR-20261113-4ds rule 10 drains an upload. The drain lets a browser that
    is still sending read the answer.
14. The transfer is recorded as every transfer is, with no storage and no
    source. A printer runs one transfer at a time, and the stop route ends this
    one too. A stop at once ends a read of the body that waits for the client,
    and over HTTP/1.1 the connection then closes after the answer.
15. The transfer runs while the request runs. A client that goes away before the
    last byte ends it as failed. A client that goes away after the last byte
    does not end it. No reader the driver holds reads the body once the transfer
    returned, and none still waits for the client then. An abort of a read
    has returned by then too. The answer waits for the printer, however long
    it takes before the first byte, between two reads and after the last byte,
    over HTTP/1.1 and HTTP/2.
16. Only HTTP has the route. A module, MQTT and a joined server send stored
    files.

Rules 9 and 10 amend ADR-20261124-3wt rules 1 and 3.
`core.api.max_upload_size` also bounds one upload to a printer. An upload to a
printer that states no length is refused at once.

Rule 13 amends ADR-20261113-4ds rules 5 and 10. A file sent straight takes the
place of a temporary copy, so it is checked as that copy is, and its body is
drained as a refused upload's body is.

### the page

17. The page sends a file straight to a printer that has the key when the
    person keeps no copy. It checks the printer's listing for the name first,
    so a large file is not sent only to be refused. The server drains a
    refused body for at most 10 seconds (rule 13), and a browser still sending
    after that may not show the answer. A send with neither `replace` nor
    `keep_both` that ends with no answer before its last byte has the printer
    read the folder again. The page waits a few seconds for that read before
    it reports the fault. A print or a flash is a second request, sent after
    the printer's answer. Until it is sent, the page asks before it closes.
18. With "keep" on, the page stores the file on the server and sends it from
    there.
19. A module's `device-upload-action` entry runs on a file sent straight once
    the printer's answer names where the file landed, and not when the send
    fails.

Rule 19 amends ADR-20261118-5q2 rule 5 for a file sent straight. That rule
runs the entry as soon as the server sends the file, because the transfer of
a stored copy outlives the page. A transfer from the request fails when the
page leaves before the last byte, so a file on its way may never land.

## enforcement

| rule | gate | state |
|---|---|---|
| 1, 4 | `TestASequentialDriverGetsTheBodyOnce` in `internal/app` | exists |
| 2 | `TestARefusalBeforeTheOpenReadsNoMoreThanTheHead` in `internal/app` | exists |
| 3 | `TestAFailedReadLeavesNothingListed` in `adapters/connector/echo`, on `connectorapitest.NewFailingSequentialContent` | exists |
| 4 | `TestASecondOpenFailsTheTransfer` in `internal/app` | exists |
| 4, 15 | `TestABodyOpensOnceFromItsStartAndNotAfterItsTransfer` in `internal/app` | exists |
| 5 | `TestADriverThatReadsPartOfTheFileFailsTheTransfer` in `internal/app` | exists |
| 6 | `TestTheHostMintsNoSequentialUpload` in `internal/printer/profile` | exists |
| 7 | `TestASequentialContentCrossesTheWireForward` in `sdk/driverwire` | exists |
| 7 | `TestAContentThatFailsPartWayIsAnErrorOnTheWire` in `sdk/driverwire` | exists |
| 8 | `TestNothingLandsInAStorageOnTheWay` in `internal/app` | exists |
| 9 | `TestADeviceUploadWithNoLengthIsRefusedUnread` in `httpapi` | exists |
| 9 | `TestADeviceUploadWithNoLengthHeaderIsRefused` in `httpapi` | exists |
| 10 | `TestADeviceUploadDeclaredOverTheBoundIsRefusedUnread` in `httpapi` | exists |
| 10 | `TestOnlyTheUploadRoutesCarryTheUploadBound` in `httpapi` | exists |
| 11 | `TestAnUploadToAPrinterTakesOperateAndWriteStorage` in `internal/app` | exists |
| 12 | `TestAPrinterWithoutTheKeyIsRefusedUnread` in `internal/app` | exists |
| 12 | `TestARefusalBeforeTheOpenReadsNoBody` in `httpapi` | exists |
| 12 | `TestASequentialSendTakesBothKeys` in `internal/printer/capability` | exists |
| 13 | `TestATakenNameIsRefusedAfterTheHeadAndKeepBothLandsAtAFreeName` in `internal/app` | exists |
| 13 | `TestAFileThatIsNotAPrintIsRefusedBeforeThePrinterIsAsked` in `internal/app` | exists |
| 13 | `TestAFileReachesThePrinterWholeOnceItsHeadIsChecked` in `internal/app` | exists |
| 13 | `TestAnEarlyRefusalReachesAClientStillSendingAFileStraight` in `httpapi` | exists |
| 13 | `TestAnEarlyRefusalOfAFileSentStraightIsAnsweredOverBothProtocols` in `httpapi` | exists |
| 13 | `TestOnlyARefusalOfTheFileItselfDrainsAFileSentStraight` in `httpapi` | exists |
| 13 | `TestReplaceLandsTheBodyWhereThePrintersFileWas` in `internal/app` | exists |
| 13 | `TestADeviceUploadWithReplaceAndKeepBothIsRefused` in `httpapi` | exists |
| 13 | `TestARefusalBeforeTheOpenNeverAbortsTheBody` in `internal/app` | exists |
| 14 | `TestTheStopRouteEndsAnUploadToAPrinter` in `internal/app` | exists |
| 14 | `TestADriverThatPanicsOnABodyFreesThePrinter` in `internal/app` | exists |
| 14 | `TestAStopEndsAReadTheClientLeftWaiting` in `internal/app` | exists |
| 14 | `TestAStopBeforeTheOpenReadsNothingMore` in `internal/app` | exists |
| 14 | `TestAnAbortEndsAReadThatWaitsForTheClientOverBothProtocols` in `httpapi` | exists |
| 14 | `TestAnAbortClosesAnHTTP1ConnectionAndNoOther` in `httpapi` | exists |
| 14 | `TestAnAbortBetweenTwoReadsClosesAnHTTP1Connection` in `httpapi` | exists |
| 14 | `TestTheStopRouteEndsAStalledUploadToTheEchoMachine` in `internal/app` | exists |
| 15 | `TestAClientLeavingMidBodyFailsTheTransfer` in `internal/app` | exists |
| 15 | `TestAShortBodyFailsTheTransfer` in `internal/app` | exists |
| 15 | `TestATransferWhoseLastByteArrivedOutlivesItsClient` in `internal/app` | exists |
| 15 | `TestABodyIsClosedOnceItsTransferReturns` in `internal/app` | exists |
| 15 | `TestAFailedDeviceUploadLiftsTheWriteDeadline` in `httpapi` | exists |
| 15 | `TestADriverThatLeavesItsReaderBehindDoesNotHoldTheRequest` in `internal/app` | exists |
| 15 | `TestADeviceThatDropsItsFetchEndsTheRead` in `internal/app` | exists |
| 15 | `TestATransferWaitsForTheAbortItStarted` in `internal/app` | exists |
| 15 | `TestABodyReadWholeIsNeverAborted` in `internal/app` | exists |
| 15 | `TestAnAbortedBodyIsNeverArmedAgainAndAReadBodyIsNotAborted` in `httpapi` | exists |
| 15 | `TestAnAbortAfterTheLastByteKeepsTheConnection` in `httpapi` | exists |
| 15 | `TestTheEchoMachineDropsABodyWhoseClientLeft` in `internal/app` | exists |
| 15 | `TestASlowPrinterIsAnsweredOverBothProtocols` in `httpapi` | exists |
| 16 | none. `SendBody` has one caller, the HTTP route | none |
| 17, 18 | the upload tests in `frontend/src/lib/stores/sends.svelte.test.ts` | exists |
| 17 | the upload tests in `packages/svelte/src/data/transfers.svelte.test.ts` | exists |
| 19 | the tests of a module's choice on a file sent straight in `frontend/src/lib/stores/sends.svelte.test.ts` | exists |

## consequences

- A file sent straight leaves no copy on the server. A transfer the page
  leaves before its last byte fails. No copy is kept for an hour to send it
  again from, and the send does not resume where it stopped. The person sends
  the file again.
- `replace` deletes the printer's file just before the bytes leave, as it
  does for a stored copy. A send that then fails part way leaves neither the
  old file nor the new one. A client going away is common here, and a stored
  copy could have been sent again.
- For a file sent straight, the server does not join a print to the send.
  The page asks for the print once the printer has answered.
- A module's `device-upload-action` entry on a file sent straight runs only
  once the file has landed, and a send that fails does not run it.
- A firmware file the page flashes takes the same path, and is flashed once
  it has landed.
- A transfer row and a `com.prusa.connect.device.transfer.started` event may
  name no storage and no source.
- For a file under a print name, the server reads the first 4 KiB of the
  body before it asks the printer anything. It holds that head in memory and
  nowhere else. A file under a print name whose head is not G-code never
  reaches the printer.

## rejected

| option | why not |
|---|---|
| a new optional interface beside `Transfers` | see [a second interface that writes bytes](#a-second-interface-that-writes-bytes) |
| a storage type that writes onto the device | it is a second address for the device's files, and the transfer still reads it in ranges |
| the driver reads the file from the server's storage | the file is still stored on the server once |
| the body held in memory before the send | memory grows with the file |
| a content from the request for every driver | a printer that asks for a range again cannot take it |
| the body read after the request returns, so the transfer outlives it | the HTTP server does not allow a read of the body once the handler returns |
| `Expect: 100-continue` before the body | a browser does not send it |
| a 411 on the storage upload too | it changes a route this record does not need |
| the same upload under POST | the request names where the file lands, and one verb keeps one operation |
| a `size` query parameter | `Content-Length` states the length, and a second number could disagree with it |
| the head checked once the file has landed, and a refused file deleted | the file would take room on the printer first, and `replace` would have deleted the printer's own file for it |
| the route under `operate` alone | a person who may only operate a printer could put any file on it and print it |
| the key minted by the host, as rule 4 of ADR-20260826-ezr asks | every Buddy profile would then list a key no Buddy printer serves |

### a second interface that writes bytes

A `SendStream` method taking a reader and a size would put the promise in a
type. It would also be a second interface that writes bytes, beside
`Transfers`, where ADR-20260826-ezr rule 6 has one. A module driver would need
a new part and a new method on the plugin wire. ADR-20261123-sat rule 16 says
a driver moves into a module with no change to its session code. The key
keeps one interface and the wire as it is, and the content that can be read
once checks the promise while the transfer runs.
