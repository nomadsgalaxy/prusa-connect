---
title: "ADR-20261210-aeb: A module sees whether its store has loaded"
description: "host.store tells a module when its first read has answered and why a read or a write was refused."
date: 2026-12-10
status: proposed
supersedes: []
amends: [ADR-20260911-4p6]
tags:
  - adr
  - frontend
  - modules
---
# ADR-20261210-aeb: A module sees whether its store has loaded

<!-- nav:related -->
> [!NOTE]
> Index: [decisions](README.md) | Amends [ADR-20260911-4p6](20260911-4p6-a-module-extends-the-ui-through-one-library-and-four-slots.md)

A module's records live on the server. The store reads them once, when the
module starts, and sends each write after it has shown the new value. A module
needs to know when the read has answered and why a read or a write failed.
Without that, a module that writes a value the core refuses sees nothing
happen.

## rules

1. `ScopedStore`, the type of `host.store`, has three more members:
   `loaded`, `error` and `ready()`. They are required, not optional, because
   every shipped core has them.
2. `loaded` is a boolean that is false until the core has answered the first
   read. It is true after a failed read too, and from the start for a store
   with no client to read from.
3. `error` is the last refusal: a write the core refused, a key the core would
   not accept, or else a first read that failed. A refused write puts back the
   old value, unless a newer write to the same key is in flight. A successful
   write clears a write error that was raised before that write was sent, so a
   refusal that arrives while a newer write is in flight stays. The error of a
   failed first read is held apart and no write clears it, because the module
   is then drawing the browser cache. A write error hides it, and it shows
   again once the write error is cleared. A write made during the first read
   keeps its value and its error when the read answers.
4. `ready()` returns a promise that settles once the first read has answered.
   It resolves when the read failed, and `error` then says why. It never
   rejects.
5. `loaded` and `error` are reactive reads, so a component that reads them
   through `host.store` redraws when they change.
6. A hand-written `ScopedStore`, such as a test double, has the three members.
7. This adds to the `store` row of the host object in ADR-20260911-4p6 rule 18.

## enforcement

`packages/svelte/src/slots/loader.svelte.test.ts` reads `loaded`, `error` and
`ready()` through the `ScopedStore` type after a failed first read. The type
check of the library and of every extension refuses a store without the three
members.

## rejected

| option | why not |
|---|---|
| optional members, read with `?.` | every shipped core has them, so the `?.` would guard against nothing |
| a rejected `ready()` when the first read fails | a module that only waits would need a `catch` to draw its cached records |
