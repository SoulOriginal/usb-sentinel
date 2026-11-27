<!-- SPDX-License-Identifier: GPL-2.0-or-later -->
# Performance

What was measured, what changed because of it, and how to measure it again.
The budgets come from `docs/design.md` §12. The performance work was done in
two halves: first the core and widget sections, then the daemon's storm
profile, latency, heap and idle cost. The live-desktop measurements are left
to a check on a real install ("Live desktop" below).

All numbers are from one machine: a laptop with a 24-core x86-64 CPU (8
performance and 16 efficiency cores, 32 threads), Manjaro, Linux 6.18,
Go 1.27.1, Qt 6.11.2, measured on 2026-11-25. The machine was not quiet: three qemu guests used 1.5 to 3 cores
throughout, and other builds pushed the load average anywhere from 1 to 23;
each section says what it was during its runs. Allocation counts don't
depend on load; times do, so every time below is a median of several runs,
and the before/after comparisons interleave old and new runs or run them
back to back.

## How to reproduce

| What | Command | Output |
|---|---|---|
| Core profiles | `make profile` (core, then `make profile-daemon`) | `build/prof/{soak,handle,snapshot}-{cpu,mem,block,mutex}.prof`, a `go tool pprof -top` summary of each as `build/prof/*.txt` (CPU, `alloc_space`, `alloc_objects`, block, mutex), benchmark output in `build/prof/{handle,snapshot}-bench.txt` |
| Daemon storm profile | `make profile-daemon` | `build/prof/storm-{cpu,mem,block,mutex}.prof`, their `go tool pprof -top` summaries `build/prof/storm-{cpu,alloc-space,alloc-objects,inuse-space,block,mutex}.txt`, and the profiled binary `build/prof/daemon.test` |
| Core benchmarks | `make bench` | `build/bench.txt` (`-count=6`, every package) |
| Allocation budgets | `make check` (its `allocs` step, `make allocs` alone): without `-race`, which changes the counts and under which the core budgets skip; `allocs` fails if one is skipped | `TestHandleAllocs`, `TestSnapshotAllocs` (core), `TestParseAllocs`, `TestBuilderAllocs` (rule), `TestClassifyAllocs`, `TestDeviceIconAllocs` (classify), `TestDecodeAllocs` (usbguard); results in `build/allocs.txt` |
| Snapshot JSON shape | `make test` | `TestSnapshotJSONSchema` (`testdata/snapshot_basic.json`) and `TestSnapshotJSONLarge` (`testdata/snapshot_large.json`, 98 devices); `go test -run TestSnapshotJSON -update ./internal/core` rewrites them |
| Widget frame budgets | `make widget-perf` | `widget/tests/tst_perf.qml`, run twice: as `make widget-test` runs, then with the Plasma theme and Breeze Dark of `make widget-shots`; every number is a `perf:` line in the output |
| Rebuilt buttons against Plasma's | `make widget-test` | `widget/tests/tst_buttons.qml`, pixel comparison in every state, plain and with the Plasma theme |
| Widget QML profile | `make widget-profile` | `build/prof/widget.qtd` (qmlprofiler over `tools/shots/shots.qml`), `build/prof/widget.txt` (the widget's own code), `build/prof/widget-libs.txt` (the Plasma and Kirigami components it uses) |
| Escape analysis | `go build -gcflags=-m ./internal/core 2>&1 \| grep -E 'escapes\|moved to heap'` | stderr |
| Process budgets: idle, latency, heap | `make perf` (about 4 minutes; meant for a quiet machine) | `TestIdleCost`, `TestSignalToPropertiesChangedLatency`, `TestHeapStableUnderSoak` log every number with the load average |
| Heap and goroutines of a running daemon | `usb-sentinel --debug-stats`, then `kill -USR1 <pid>` | one `msg=stats` line in the log |
| Signal decode cost | `go test -run '^$' -bench BenchmarkDecode -benchmem ./internal/usbguard` | stdout |

Comparing two versions of the core: build both test binaries and run them
alternately, each lead swapping per round, pinned to P-cores, then take the
medians (benchstat was not installed here, so the medians below are taken by
hand):

```sh
git worktree add /tmp/base <old commit>
(cd /tmp/base && go test -c -o /tmp/old.test ./internal/core)
go test -c -o /tmp/new.test ./internal/core
cd internal/core
for r in 1 2 3 4 5 6; do
  for v in old new; do   # swap the order on even rounds
    taskset -c 8,10,12,14 env GOMAXPROCS=4 /tmp/$v.test -test.run '^$' -test.bench . -test.benchmem -test.count 1 >> /tmp/$v.txt
  done
done
```

## Core (daemon)

`make profile` profiles the core soak (`TestSoak100kEvents`: five seeds of
100 000 random events over 200 devices, with every invariant checked after
every event) and the core benchmarks (`BenchmarkHandleInsert`,
`BenchmarkHandleModeSwitch`, `BenchmarkSnapshot10/100/1000`: snapshot build
plus `json.Marshal`). The integration signal storm profile is in "Daemon: the integration signal storm" below.

### Profiles before

**Soak**, CPU (2.43 s of samples): no daemon function above 10 % flat. The
top entries by cumulative time were the soak's own invariant checker,
`CheckInvariants` 30 % (`checkHistory` 25 %, with most of the
`runtime.mapaccess2_faststr` 23 %), then `Handle` 32 % (of which
`parseDevice` 15 %, `rule.Parse` 14 %, the history record 10 %). Allocated
objects: `rule.Rule.clone` 25 % (all from `rule.ModeRule` in the history's
`recordMode`), `rule` parser strings 9 %, `history.export` 8 % (the soak
calls `History()` twice every 64 events). Allocated bytes: `history.export`
26 %, `parseDevice` 20 % cumulative.

**Handle** (insert + remove of one device among 20, 45 allocations):
`rule.Rule.clone` 38 % of the objects, `rule` parser strings 13 %, the
effects and state that `arrive` and `linger` create 15 %.

**Snapshot1000** (4 to 7 ms per build + encode here): CPU two thirds
`json.Marshal` (Go 1.27 runs `encoding/json` on json/v2), one third the
build (`physicalDevices` 21 %), plus GC. Allocated objects (15 022 per
snapshot): `rule.WholeDeviceAllow`, called for every connected device only to
fill `canAllowDevice`, 38 %; `Key.MarshalText` 15 % (its
`strings.Builder` writes alone 10 %); the mode ref string, built twice per
connected device, 11 %; `strings.ToLower` in `classify.DeviceIcon` 6 %; map
growth in `physicalDevices` 6 %.

**Block and mutex** profiles: empty for the core (it runs on one goroutine;
the block profile shows only the test framework waiting for its test, the
mutex profile 10 ms of runtime-internal locking).

**Escape analysis** (`-gcflags=-m`) on the hot paths: the snapshot's
`*ConnectedDevice`, `*RuleRef` and `*PreviousMode` must be heap objects (the
JSON contract has them null or an object); avoidable were the mode ref
strings built per snapshot, the unsized `Modes` slice growing by append, and
the maps that grew from empty.

### Changes

| Change | Where | Why |
|---|---|---|
| `rule.CheckWholeDeviceAllow` returns `WholeDeviceAllow`'s error without building the rule; the snapshot uses it for `canAllowDevice` | `internal/rule/build.go`, `internal/core/snapshot.go` | 38 % of the snapshot's allocations built a rule only to be thrown away |
| `rule.ModeRuleText` gives `ModeRule(dev, t).String()` without the deep copy; `recordMode` compares the text first and copies only when it stores a new rule | `internal/rule/build.go`, `internal/core/history.go` | the copy was 38 % of Handle's allocations, and most records find the text unchanged |
| `Key.AppendText` (`encoding.TextAppender`): JSON appends a key's External form straight into its buffer; `MarshalText` and `External` use it too | `internal/core/types.go` | json/v2 prefers `AppendText` over `MarshalText`, through the same quoting call, so the bytes are the same |
| The mode ref is made once in `parseDevice` | `internal/core/devices.go` | it was built twice per connected device per snapshot |
| `physicalDevices` keeps its cards in one slice with a map of indexes into it, sized up front, as are the `hashKeys` map and `physical`'s `Modes` | `internal/core/snapshot.go` | map and slice growth; indexes rather than pointers, so a card can't be lost if the slice ever moved |
| `classify.DeviceIcon` checks for a mouse-and-keyboard mode before it lowers the name | `internal/classify/icon.go` | `strings.ToLower` allocated once per device per snapshot; same result |
| `Machine.emit` starts the effect slice with room for four | `internal/core/machine.go` and the files that emit effects | most events have two to four effects; the slice grew 1, 2, 4 |

The snapshot JSON is byte-identical. The golden file
(`internal/core/testdata/snapshot_basic.json`) is unchanged, and a second,
larger golden (`testdata/snapshot_large.json`, `TestSnapshotJSONLarge`) now
pins every field at scale: 98 devices, 41 prompts, whole-device, mode and
custom rules (one the parser can't read), rules for devices that aren't
connected, previous modes, devices in their grace period, outcomes and a
result that worked and one that failed. The test passes unchanged on the
commit before these changes (b1df36c), so the old code wrote the same bytes.
Before that golden existed, a throwaway test hashed the JSON of 6 250 soak
snapshots (seeds 1 to 5, every 16th of 20 000 events, with `newSoak` and
`s.next()` as `runSoak` uses them), the history JSON every 256 events, the
1000-device snapshot and the basic golden: the same SHA-256 before and after.

### Results

Allocations per operation (`-benchmem` medians of the pinned run). The
counts barely move between runs (Snapshot1000 by a handful); the bytes vary
with the JSON buffer's growth:

| Operation | Allocations before | After | Bytes before | After |
|---|---:|---:|---:|---:|
| Handle insert + remove | 45 | 26 | 2 216 | 1 848 |
| Handle mode switch | 51 | 31 | 2 508 | 2 028 |
| Snapshot + JSON, 10 devices | 157 | 52 | 20.0 KB | 18.4 KB |
| Snapshot + JSON, 100 devices | 1 472 | 386 | 220 KB | 192 KB |
| Snapshot + JSON, 1000 devices | 15 026 | 3 714 | 4.80 MB | 4.04 MB |

The allocation budget tests now start from the new counts (26, 52 and 385,
plus 20 %), so a regression fails `make test`.

Time per operation, medians of six interleaved runs each:

| Benchmark | Before, pinned | After, pinned | Change | Before, unpinned | After, unpinned | Change |
|---|---:|---:|---:|---:|---:|---:|
| HandleInsert | 2 910 ns | 2 466 ns | −15 % | 4 212 ns | 3 504 ns | −17 % |
| HandleModeSwitch | 3 200 ns | 2 591 ns | −19 % | 4 750 ns | 3 780 ns | −20 % |
| Snapshot10 | 33.2 µs | 29.6 µs | −11 % | 48.1 µs | 40.2 µs | −16 % |
| Snapshot100 | 336 µs | 284 µs | −15 % | 449 µs | 367 µs | −18 % |
| Snapshot1000 | 4.25 ms | 3.47 ms | −18 % | 5.25 ms | 5.50 ms | within noise |

Pinned: `taskset -c 8,10,12,14`, `GOMAXPROCS=4`. In the pinned run the
fastest "after" sample of every benchmark beats the fastest "before" one. The
unpinned Snapshot1000 samples spread from 4.5 to 8.2 ms on both sides, so
that run shows no difference either way. After the changes,
`json.Marshal` is about 70 % of Snapshot1000 and the build about 28 %. In
the allocation profile, what is left is what the output itself needs:
`ConnectedDevice` and the `Modes` slice per device, the mode-source slice,
the risk reasons.

The soak's run time did not change measurably: 0.29 to 0.52 s per seed
after, 0.29 to 0.74 s before (three interleaved runs, budget 2 s). The soak
spends most of its time in its own invariant checks.

### Not changed, and why

- **The JSON encode (70 % of a large snapshot).** Encoding each device once
  and reusing the bytes while it is unchanged would need pre-encoded JSON in
  `core.Snapshot`, which changes the snapshot contract. That is an
  architectural change, so it was left alone. The shell can still skip
  encoding an unchanged snapshot (`Machine.Seq` changes exactly when the
  content does) and reuse its encode buffer. That belongs to the runner.
- **`rule.Parse` allocations** (one per string attribute): they come from the
  `*string` fields of `rule.Rule`, which tell "absent" from "empty".
- **`Rule.clone` in the soak (15 % of its objects after).** The soak flips
  device targets at random, so history really stores a new rule text that
  often. A real device keeps its target from plug to plug.
- **`CheckInvariants`** (30 % of the soak's CPU): the soak's own check after
  every event, test code.
- **`Machine.History()`** (the soak calls it twice every 64 events; 26 % of
  the soak's bytes): this is the daemon's persist path. The core emits
  `SaveHistory` after nearly every device event (a device's last-seen time
  changes), and the shell then calls `History()` and writes the file. Each
  call copies at most 64 devices × 16 modes, so it isn't a hot path in the
  core; whether to write that often is for the runner to decide (coalescing
  the writes).
- **The risk reasons slice** (one allocation per device with a risk, per
  snapshot):
  sharing one slice between snapshots would let one consumer's change leak
  into the machine.

**Labels.** The brief named string building in labels. The mode labels and
phrases ("File transfer (MTP/PTP)", "storage and keyboard") are built by
`classify.Classify` (`join` in `internal/classify/classify.go`) once per
device rule parsed, that is once per insert or update, not per snapshot:
about 1 µs and 15 allocations for a six-interface device
(`BenchmarkClassify`), about 8 % of the soak's allocated objects with what
it calls. The snapshot only copies the stored label. Nothing to change there;
the per-snapshot string building that did matter (the mode ref, key
escaping, the lowered name in `DeviceIcon`) is in the table above.

## Widget

Numbers in this part come from the committed tests unless a paragraph says
otherwise; "scratch" numbers were taken with throwaway tests, and each says
how to repeat it.

### Frame budgets (`make widget-perf`)

`widget/tests/tst_perf.qml` holds every wall-clock assertion of the widget;
`make widget-test` runs every other test file and asserts no time. Before
the performance work the budgets were asserted inside `tst_model.qml` and
`tst_views.qml`, where they failed under heavy parallel load (model median
6 to 7 ms against 5 ms). `tst_views.qml` still checks the in-place updates
untimed (over 20 updates, the same row objects stay and the expanded row
stays expanded).

`make widget-perf` runs the file twice. First as `make widget-test` runs
(offscreen, no desktop theme), then with the Plasma theme and Breeze Dark
of `make widget-shots` (`QT_QPA_PLATFORMTHEME=kde`, `tools/shots/kdeglobals`).
Only the second draws Plasma's buttons from their SVG theme. It is closer to
a real session, and it found the error note's cost that the first hid (see
"Error note").

| Budget | Plain, median | Plasma theme, median | Max seen |
|---|---:|---:|---:|
| `model.js` parse + view-model pass, 100 devices: < 5 ms | 1.75 to 4.5 ms | 1.75 ms | 9 ms |
| 200 single-device updates of a 100-device list: < 4 ms median, no row recreated | 1 to 2 ms (mean 0.76 to 2.03 ms) | 1 ms (mean 0.76 ms) | 8 ms |
| Page switch question → outcome: < 16 ms | 1 to 2 ms | 1 to 2 ms | 24 ms |
| Page switch outcome → list: < 16 ms | 1 to 2 ms | 1 to 2 ms | 3 ms |
| Pressing an answer (everything else locks): < 4 ms | 1 ms | 0 to 1 ms | 2 ms |
| The error note after a failed answer: < 4 ms | 1 ms | 2 ms | 3 ms |
| Pressing Undo on the outcome page (the page locks): < 4 ms | 0 ms | 0 ms | 1 ms |
| Pressing a list row's action, fixture d: < 4 ms | 0 ms | 0 ms | 1 ms |
| Pressing a list row's action, 100 devices: < 4 ms | 0 to 1 ms | 0 to 1 ms | 1 ms |
| The first 100-device snapshot on the (empty) list page, no budget | 45 to 129 ms | 52 ms | |

Ranges are over the runs of the day, at load averages of 1 to 23 (the high
ends come from the run at 23). Before the performance work, under light
load, the first four measured 1.75 to 2.25 ms, a 1 ms median with a 6 ms
max, and 1 ms. The first load of 100 devices is a one-off: rows are made for
the visible part only.

`test_5_enabled_change_per_control` logs what one `enabled` change costs per
kind of lockable button, timed side by side in the same run, and asserts
that the widget's own cost less than half of Plasma's flat ToolButton:

| One enabled change | Plain | Plasma theme |
|---|---:|---:|
| Plasma's flat ToolButton | 620 to 730 µs | 290 µs |
| FlatToolButton (the widget's, see "Answer lock") | 160 µs | 40 µs |
| AnswerButton | < 10 µs | < 10 µs |

How the transitions are timed: assign the snapshot (or click), then
`waitForItemPolished` on the page. That call processes events and, while a
polish is still pending, sleeps 10 ms between checks. The offscreen platform
also delivers update requests on a 5 ms idle timer (`QT_QPA_UPDATE_IDLE_TIME`).
A change that needs a second polish pass therefore reads up to about 10 ms
high. The budgets accept that; it errs on the slow side.

### Answer lock

Pressing an answer locks every control that could send a second request, so
a second password dialog can't be opened from the popup. Each control's
`enabled` turns false, and true again when the result comes. An `enabled`
change cascades to every item inside, and each item that carries an attached
`Kirigami.Theme` or is a KSvg frame then re-resolves its colours. Plasma's
buttons also turn on a layer (an offscreen texture) for their background
when disabled. Hidden controls pay too.

Before: in a scratch profile of ten presses at each width (qmlprofiler over a
copy of `tst_perf.qml`'s press, summarised per binding), a press took
15.5 ms. It was all property writes: the visible answers (3.0 ms), the two
hidden "More" answers (3.1 ms), "More choices" (2.6 ms), the gate checkbox
(2.4 ms; hidden in that fixture) and the Start button of the status page
waiting on the shelf (3.0 ms). Their JavaScript was about 0.03 ms. Without
the profiler the same press took 10 to 13 ms (plain) and 3 ms (Plasma
theme). In a scratch benchmark that flips `enabled` 100 times on one
control, the old AnswerButton took 0.75 to 1.45 ms per change, Plasma's
Button about 1.5 ms, its CheckBox 0.9 ms and its ToolButton 1.2 ms. A bare
`T.AbstractButton` took nothing measurable.

Changes (all in `widget/contents/ui`):

- **AnswerButton** carries no Kirigami.Theme and no Plasma control while idle.
  Its colours come from the page's `ButtonStyle`, one never-disabled holder
  of Kirigami's Button colour set; its labels are the `T.Label` that
  Plasma's Label wraps, set up the same way; the spinner is made only while
  it spins. A disabled answer now keeps the enabled colours under its 45 %
  opacity, which is what mockup c specifies (`.btn.disabled { opacity: .45 }`).
  Before, the disabled colour group also dimmed its frame. This is the only
  visible change; it shows in screenshots c and h.
- **"More choices"** is `FlatToolButton`: Plasma's flat ToolButton rebuilt
  from the same public parts (its content layout, its padding, its hover,
  pressed and focus frames, with their fades). The frames are made only
  while they show (`ButtonFrame`), which a disabled button never does. The
  padding comes from `ButtonStyle` (one invisible frame read for its
  margins).
- **Pages on the shelf** don't follow the lock: `PageBase.locked` is
  `visible && full.actionsLocked`. The gate follows the lock only where it
  shows.

After, in the same scratch profile: a press is 0.77 ms in the plain
environment, 0.57 ms of it "More choices", and 0.24 ms with the Plasma theme.
The answers' `enabled` writes take about 0.01 ms each. Timed by
`tst_perf.qml` (no profiler): 1 ms plain and 0 to 1 ms with the Plasma
theme. The same test on the old widget (copy `tst_perf.qml`,
`ViewTestCase.qml` and `FakeBackend.qml` into a checkout of 3e95bb4): 13 ms
plain, 3 ms with the Plasma theme.

Rendering is unchanged at rest, hovered, pressed, focused and disabled.
`widget/tests/tst_buttons.qml` draws Plasma's ToolButton beside
FlatToolButton, and Plasma's Button beside RaisedButton (below), and
compares the pixels in each state. `make widget-test` runs it plain and
again with the Plasma theme, so a Plasma update that changes its buttons
fails there. Every screenshot of `make widget-shots` is identical too, except
c and h, as said above. FlatToolButton takes Plasma's colour set
(`Kirigami.Theme.colorSet: Button`, inherited when flat): without it the
disabled text came out a shade darker, which the test caught. That costs it
about 50 µs per enabled change, which still leaves it at a quarter of
Plasma's cost or less.

The rebuilt buttons (and PrimaryButton) have no Alt + letter mnemonic, as
Plasma's buttons do. Plasma draws the mnemonic's underline with rich text,
and the widget's labels are plain text throughout (device-supplied text
never reaches rich text). An Alt shortcut nobody can see would not help, so
the popup is inconsistent here: Plasma's remaining buttons (footer, list
rows, outcome actions) keep theirs. The design's keyboard model (Tab, the
arrows, Enter, Escape) doesn't use mnemonics.

### Error note

When an answer fails, the question page shows a note with Try again and
Copy error details (mockup k).

Before: the note's buttons were Plasma Buttons, made when the error came. In
the plain environment the note took 7 ms; with the Plasma theme, 9 to 11 ms.
Scratch measurements of first showings with update requests delivered at
once (`QT_QPA_UPDATE_IDLE_TIME=0`, Plasma theme) located it:

- the note without buttons: 0 to 1 ms;
- each Plasma Button: about 2 ms the first time it is shown, its parts
  (frames, icon, label) shown on their own about 0;
- the same Button shown again: 0 ms.

Changes:

- The question page's note makes its two buttons once and shows them on an
  error (`Note.actionsShown`, `Model.ERROR_ACTIONS`).
- The buttons are `RaisedButton`: Plasma's raised Button rebuilt from the
  same public parts. Shadow and frame are always drawn; the focus, hover,
  pressed and focused backgrounds are made while they show. The padding
  follows the frame that shows, as in Plasma, and the content gets Plasma's
  highlighted look where the theme asks for it. Two of them show for the
  first time in 1 ms (median, scratch), two Plasma Buttons in 3 ms.
- The status page's Copy error details is a `RaisedButton` too. Its Start
  USBGuard is a `T.Button` with Plasma's content: it draws its own
  background, so Plasma's would only be built and re-styled for nothing.
- The other pages' action notes (list, outcome, status) still make their
  buttons when an error comes. Kept made and only shown, they would be laid
  out one frame late, after the page around them, and the view test that
  clicks Try again at once would miss.

After (`tst_perf.qml`): 1 ms plain, 2 ms with the Plasma theme, against 7
and 11 ms for the old widget in the same test. Under the profiler (scratch,
as for the press): 0.75 and 1.09 ms for the whole transition; before, 20.6 ms in the
plain environment (recorded at load average 12, the press's 15.5 ms with it).

### Widget profile (`make widget-profile`)

qmlprofiler records the whole shots run: every mockup state at 650 and
400 px, about 26 s, 800 frames, 430 000 to 445 000 timed ranges.
`tools/qtdtop` summarises the trace. It shows self time (a range minus what
is nested in it), calls, the slowest call, and the most self time within one
frame. It also shows how many frames an event went over 1 ms in, out of the
frames it ran in. Frames here are the scene graph's render-loop frames.
Between them the test runs its own JavaScript, sometimes for a whole state,
so a "frame" in this harness can hold more than a real one.

**The trace needs re-pairing.** The qmlprofiler that ships with Qt 6.11
writes each range's start and event correctly. It then hands out the end
times of a nesting group last-first, so sibling ranges get each other's ends
and about half the durations come out negative: 222 544 of 445 151 in the
first recording, and 90 of 216 even in a five-line test. Ranges of one type
nest properly, since they all run on the engine's thread. So `qtdtop`
matches each end with the latest open start of its type, in time order (on
an exact tie, the start first). It prints how many ranges were left unpaired
and how many still cross another; every recording here had 0 of each.
Without the re-pairing, the summary shows absurd figures: self times longer
than the whole trace, negative totals.

**Bindings over 1 ms in a frame**, the old and the new widget recorded back
to back at load 6 to 9 (`over in N of M frames` is the frames where the
entry took more than 1 ms of its own, out of the frames it ran in):

| Entry | Old (3e95bb4) | New |
|---|---|---|
| `QuestionPage.qml` answer buttons' `enabled` | 2.0 ms, 4 of 33 | gone |
| `QuestionPage.qml` "More choices" `enabled` | 1.35 ms, 2 of 41 | gone |
| `QuestionPage.qml` notes column `visible` (the error note) | 4.1 ms, 2 of 40 | 1.25 ms, 1 of 40 (0.5 to 1.0 ms in two other recordings) |
| `StatusPage.qml` buttons row `visible` (USBGuard down) | 2.1 ms, 2 of 62 | gone |
| `Note.qml` title `text` | 8.8 ms, 1 of 101 | 6.3 ms, 1 of 105 |
| `Note.qml` text `text` | 3.1 ms, 1 of 107 | 1.2 ms, 1 of 111 |
| `FullRepresentation.qml` `showPage` (a function) | 3.6 ms, 9 of 50 | 3.5 ms, 6 of 50 |
| `ModeTable.qml` menu button `onClicked` (a handler) | 1.7 ms, 1 of 1 | 1.5 ms, 1 of 1 |
| `ListPage.qml` `focusPrimary` (a function) | under 1 ms | 1.1 ms, 1 of 8 |
| single expressions (`AnswerButton` colour or name, `narrow`) | 1.0 ms, 1 of 33 and 1 of 34 | 1.4 ms, 1 of 28 |
| total | 10 | 7 |

What is left:

- **Note title and text.** They run once in the whole run, the first time a
  note shows any text (screenshot b, then b2). That is Qt's first layout of
  text in that font and weight; every later note takes about 0.01 ms.
- **The error note's column** (k): the first show of the note and its two
  RaisedButtons. Timed without the profiler, the whole transition is 1 to
  2 ms (above). The profiler adds its own cost for each of the 65 bindings
  that run inside it.
- **`showPage`**: the StackView's replace and the first show of a page's
  controls. In the shots every state is a fresh popup, so every switch is a
  first one. Page switches on a popup in use take 1 to 2 ms (above).
- **`onClicked` of the mode menu** opens Plasma's menu, once, on a click.
- **`focusPrimary`** gives the list its first focus, once.
- **Single expressions over 1 ms** (a colour, an accessible name, a
  `visible`): a trivial expression whose one slow call in 28 to 111 is a
  garbage-collection pause or preemption landing there. They move between
  recordings.

Binding expressions themselves stay cheap. The "expression for …" entries
(the evaluation, signal handlers aside) average at most 53 µs per
evaluation. `model.js` `parse` takes at most 0.2 to 0.37 ms per snapshot.
The largest entries from the libraries (`build/prof/widget-libs.txt`) are
Plasma's `ToolButton` and `Button` size bindings, and one Kirigami
font-metrics call at start-up (about 9 ms, once).

### Action lock

A press on the outcome page (Undo, Block now, Forget this mode, a mode's
menu) or on a list row (its action, its mode menu, its other actions) locks
the page's other actions until the result comes, as the answers do.

Before, it disabled each control (`enabled: !locked`), each a Plasma Button,
ToolButton or menu button, so every created row paid for its own. Timed by
`tst_perf.qml` (`test_6` to `test_8`) at load 1.3:

| Press | Plain | Plasma theme |
|---|---:|---:|
| Undo on the outcome page | 8 ms | 2 ms |
| A list row's action, fixture d | 9 ms | 2 ms |
| A list row's action, 100 devices (17 to 18 rows made) | 19 ms | 6 ms |

`run()` already refuses every action while the lock holds, keys included.
Disabling each control therefore only changed the look and what a screen
reader says. Now each page locks once:

- **The look**: 45 % opacity, as the mockup's `.btn.disabled` gives any
  disabled button (`final.html` line 142). On the outcome page it applies to
  the action row and the mode table. On the list it applies to every row
  but the busy one, which keeps its spinner clear.
- **The pointer**: one `MouseArea` (`lockShield`) over the outcome page's
  content or over the list, enabled only while locked. It takes hover and
  every button, so nothing under it reacts. It ignores the wheel, so the list
  still scrolls.
- **Keys** still reach the controls, and what they trigger is refused by
  `run()`. Focus can stay on or move to a locked button; it does nothing
  there.
- **Accepted trade-off**: a screen reader doesn't announce those buttons as
  disabled during the lock. The polkit dialog has the focus then.

After, same tests and load:

| Press | Plain | Plasma theme |
|---|---:|---:|
| Undo on the outcome page | 0 ms | 0 ms |
| A list row's action, fixture d | 0 ms | 0 ms |
| A list row's action, 100 devices | 1 ms | 0 ms |

Under the profiler (scratch: `tst_perf.qml` with each press in a named
function, qmlprofiler, then the self time of everything nested in it, summed
per call):

| Press | Plain | Plasma theme |
|---|---:|---:|
| Outcome page | 0.11 ms | 0.15 ms |
| List row, fixture d | 0.30 ms | 0.41 ms |
| List row, 100 devices | 0.43 ms | 0.56 ms |

On 100 devices the 18 rows' `locked` bindings take 0.10 ms between them.
`tst_views.qml` checks the lock: the dimming, a click and a key press
(Space on Undo, Enter on a row reached with Down) during it sending
nothing, and the release.

The status page keeps `enabled: !locked` on its one button, Start USBGuard.
Since round 1 that is a `T.Button` with no Plasma frames, so the change is
cheap.

## Daemon: the integration signal storm

`make profile-daemon` profiles the daemon through the storm of `TestSignalStorm10k`: 10 000 USBGuard signals over 200 devices, as fast as the fake sends them, with no widget attached. So the daemon also posts and closes 1 778 notifications. In all it reads about 15 300 D-Bus messages and sends 12 to 16 snapshots.

**How the built daemon is profiled.** `TestProfileDaemon` (`cmd/usb-sentinel/profile_test.go`, `perf` tag) runs the daemon's `run` inside its own test binary. go test's `-test.cpuprofile`, `-test.memprofile`, `-test.blockprofile` and `-test.mutexprofile` then cover it, and the profiles are written when SIGTERM ends it. `TestProfileSignalStorm` (`e2e/profile_test.go`, `integration && perf` tags) drives it with e2e's storm. The release build has no profiling code and nothing listens.

**Before.** CPU, 1.4 to 1.6 s over a 4.7 s run:

- Flat above 10 %: only the socket syscalls (10.6 %).
- Half the CPU is godbus reading and decoding incoming messages (`inWorker` 50 %, `decode` 24 %).
- godbus re-encodes every received message to validate it (`EncodeTo` 12 %).
- The runner loop is 14 % (core `Handle` 6 %, snapshot publish 5 %), the notification worker 9 %, GC about 10 %.

Allocations, 5.0 M objects and 243 MB:

- godbus `decode` 34 % flat (51 % cumulative), `validSingle` 10 %, `reflect.unsafe_New` 9.6 %; godbus `ReadMessage` 76 % cumulative.
- `usbguard.Decode` 5.4 % of the objects (3.9 % of the bytes, 2.8 % of the CPU). It checked the body with `dbus.SignatureOf` and copied it with `dbus.Store`, attribute map included, which it never used.

The block profile shows only goroutines waiting for work. The mutex profile shows 0.7 ms of contention in all.

**Change.** `usbguard.Decode` reads the body with type assertions. godbus decodes each D-Bus type to one Go type, so this checks the signature exactly as before.

| | Before | After |
|---|---:|---:|
| `BenchmarkDecode` (four signals) | 12.9 µs, 133 allocations, 3 560 B | 0.16 µs, 3 allocations, 136 B |
| Storm: allocated objects / bytes | 5.0 M / 243 MB | 4.6 M / 221 MB |
| Storm: daemon CPU until caught up (8 interleaved runs, load 2.5 to 5) | 1 017 ms mean | 965 ms mean (-5 %) |

`TestDecodeAllocs` pins one allocation per signal. The storm's wall time doesn't change: it is bound by the sender and lands on the 50 ms publish ticks.

**Not changed, and why.**

- **godbus's decode (84 % of the objects after).** It is the vendored dependency: about 260 objects and 9.5 KB per received message, plus a re-encode to validate each one. It decides the storm's memory peak, but a real desktop sees a few signals a minute.
- **Reusing the snapshot encode buffer in `runner.publish`.** 1 % of the objects. Most of publish's bytes are godbus's `Emit`. A kept buffer would hold the largest snapshot in the heap for good, to save one copy per publish at most 20 times a second.
- **Escape analysis** (`-gcflags=-m`) of runner, api, notify and usbguard: only the events boxed as `core.Event` escape on hot paths, by the API's design.

## Daemon latency

`TestSignalToPropertiesChangedLatency` runs the release build on private buses with a widget attached. A signal is timed from just before the fake USBGuard emits it to the widget's first `PropertiesChanged` that shows it. AllowOnce is timed from just before the widget's call to the moment the bus routes `applyDevicePolicy` to the fake (`testbus.Monitor.CallTimes`).

| Budget | Final run (load 2.6 to 3.5) | Heavy-load run (load 17 to 33) |
|---|---|---|
| 1 000 isolated signals, 100 ms apart: p50 ≤ 3 ms, p99 ≤ 10 ms | p50 1.37, p90 1.71, p95 1.84, p99 2.17, max 3.10 ms | p50 1.16, p99 3.59, max 15.2 ms |
| Bursts of 50 (40 bursts): first publish ≤ 10 ms | p50 2.90, max 4.63 ms | p50 2.22, max 3.72 ms |
| Bursts of 50: final state ≤ 60 ms after the burst ends | p50 49.2, max 51.95 ms | p50 49.7, max 51.4 ms |
| 500 AllowOnce calls: p99 ≤ 10 ms | p50 0.87, p99 1.42, max 1.86 ms | p50 0.71, p99 1.15, max 1.65 ms |

Of an isolated signal's 1.4 ms, one bus hop takes about half. A plain client on the system bus gets the same signal after p50 0.51 ms (p99 0.91 ms), which is when the daemon has it. From there to `PropertiesChanged`, including the session-bus hop, is p50 0.85 ms (p99 1.50 ms). The burst's final state at about 49.5 ms is the 50 ms coalescing window: the first change is published at once, the rest together when the window closes.

## Heap stability

`TestHeapStableUnderSoak` runs 50 000 USBGuard signals through the release build (random plug, unplug and retarget over 200 devices, no widget). It unplugs everything, waits until the daemon is quiet and reads its statistics. It then does the same with 50 000 more.

**How the statistics are read.** The daemon's `--debug-stats` flag (off by default) makes SIGUSR1 collect garbage and log one line: `msg=stats heap_inuse=… heap_alloc=… heap_objects=… heap_sys=… stack_inuse=… sys=… gc=… goroutines=…`. Nothing listens; it is the log, like everything else the daemon reports.

| | After 50 000 | After 100 000 |
|---|---:|---:|
| HeapInuse (final run, load 3.3) | 3 588 096 B | 3 563 520 B (-0.7 %) |
| HeapAlloc | 1.09 MB | 1.16 MB |
| Heap objects | 2 862 | 2 888 |
| Goroutines | 17 | 17 |

Over seven runs at load 1.6 to 12.5, the HeapInuse change was -3.0 % to +5.0 % (budget < 10 %), and the goroutine count was 17 at both points every time. The live heap stays at 1.1 MB; HeapInuse's ±5 % is partly used spans. During each run of 50 000 signals the RSS peaks at 18 to 21 MB, while godbus's decoding makes most of the garbage (84 % of the storm's allocations). It falls back to 14 to 16 MB.

## Idle cost

`make perf`, `TestIdleCost`: three allowed devices, widget attached, 5 s settle, one idle minute (final run, load 3.5):

| Budget | Measured |
|---|---|
| CPU ≤ 10 ms per 60 s | 0 ticks; 0.020 ms by schedstat (all threads) |
| ≤ 20 wakeups | 2 voluntary context switches, all threads |
| RSS < 12 MB | 7.4 MB: 2.5 MB anonymous, 4.9 MB the mapped binary, no huge pages |

**Transparent huge pages.** With THP set to `always` (Manjaro's default), the kernel backs the daemon's small Go heap with 2 MB huge pages it never fills. The idle RSS was 9.5 to 11.6 MB, of which 4 to 6 MB were huge pages. `GODEBUG=disablethp=1` brings it to 7.4 to 7.5 MB.

| Setting | Idle RSS (alternated runs) |
|---|---|
| none | 9.5 to 11.6 MB |
| `prctl(PR_SET_THP_DISABLE)` from the program | 8.4 to 9.6 MB (pages faulted before `main` stay huge) |
| `GODEBUG=disablethp=1` | 7.4 to 7.5 MB |

The runtime reads that setting only at start, so the unit sets it (`Environment=GODEBUG=disablethp=1`). `make perf` starts the daemon with the unit's environment.

The Go runtime marks the `disablethp` key for removal in a future release and silently ignores unknown keys, so a toolchain upgrade can quietly bring the extra 2 to 4 MB back. To notice, on a THP=`always` machine (`cat /sys/kernel/mm/transparent_hugepage/enabled`) check the huge pages the process holds: `TestIdleCost` prints them ("in huge pages"), and on a running install `grep AnonHugePages /proc/$(systemctl --user show -p MainPID --value usb-sentinel)/smaps_rollup` prints 0 kB with the key working and a few MB without it. `MemoryCurrent` is the cgroup's charge (it includes page cache and kernel memory), so it can't be compared with the RSS figures. The 12 MB test budget does not catch it, because it sits above the range without the key.

## Live desktop

> **Still to be measured on a real install, not here:** also check that the unit's `GODEBUG=disablethp=1` is in effect (`systemctl --user show usb-sentinel -p Environment`) and note the daemon's RSS. Then: plasmashell RSS with and
> without the widget (< 15 MB delta), tray popup auto-open to the first
> painted frame (< 150 ms), no frame > 33 ms while 20 devices change state.
