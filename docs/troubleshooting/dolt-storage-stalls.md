---
title: Diagnose a Dolt Storage Stall
description: Recognize and measure a Dolt server that is frozen because the storage under it cannot complete an fsync.
---

## Overview

Dolt calls fsync on every commit, and one stalled commit freezes the whole
server. `bd` gives up on a read after 10 s, so the storage that holds the Dolt
data directory has to meet this requirement:

| One fsync in the data directory | Verdict |
|---|---|
| Under 1 s | Healthy |
| 1 s or more | Warning |
| 5 s or more, or never finishes | Error: every query waits on the storage |

Keep the data directory on a filesystem that is not nearly full and is not
shared with swap, scratch space, or build output.

## Symptoms

- Every `bd` command hangs, or fails with `invalid connection` or `i/o timeout`.
- The `dolt-health` order fails and reports that the Dolt server is running but
  did not answer a 5 s probe.
- The Dolt process is alive and the CPU is mostly idle.

## Measure

Run the doctor check:

```bash
gc doctor --check dolt-fsync-latency
```

It times one small write and fsync in the data directory, and returns within the
error threshold even if the fsync never does. To run the same probe with your
own bound, pass the data directory, which is `.beads/dolt` under the city by
default:

```bash
gc dolt-state fsync-probe --dir <data-dir> --timeout-ms 5000
```

`status unfinished` means the fsync had not returned when the bound expired.

One short probe can miss an intermittent stall. A slow or unfinished probe
proves the problem; a fast one does not rule it out, so measure again while the
symptoms are present.

On Windows the probe cannot measure: the doctor check warns, and the restart
guard described below lets the restart proceed.

## What not to do

Do not restart Dolt. A restart cannot repair storage, and recovery adds fsync
load to a disk that is already behind. Fix the storage instead.

Before gc restarts a Dolt that is running, it probes the data directory, and it
holds back the restart if the fsync takes as long as the warning threshold or
does not finish. The guard also covers provider-owned scopes and a Dolt that is
running but not yet listening. If the probe cannot measure, the restart goes
ahead with a warning. Stopping Dolt on purpose is never held back.

The guard does not prevent or shorten a stall, and it has not yet been observed
to fire during one.

If you have decided a restart is required anyway, override the guard:

```bash
gc dolt restart --force
```

## Thresholds

| Variable | Default | Controls |
|---|---|---|
| `GC_DOLT_FSYNC_WARN_MS` | `1000` | The doctor warning, and how long the restart guard waits for its probe |
| `GC_DOLT_FSYNC_ERROR_MS` | `5000` | The doctor error, and how long the doctor check waits for its probe |

Set them, in milliseconds, in the environment of the process that runs the check
or the restart. A value that is not a positive integer is ignored. On macOS an
fsync also flushes the drive cache and is slower, so you may need higher
thresholds there.
