# SPDX-License-Identifier: GPL-2.0-or-later

GOBIN ?= $(HOME)/go/bin
FUZZTIME ?= 30s
GOFILES = $(shell find . -name '*.go' -not -path './vendor/*' -not -path './.worktrees/*' -not -path './.dev/*' -not -path './build/*')

.PHONY: check lint test cover fuzz-short bench profile vuln installer-test install uninstall \
	widget-test widget-perf widget-shots widget-profile

# `test` is not a prerequisite: `cover` runs the same packages with -race and
# also the integration-tagged tests (a superset), so a second full run of the
# suite would only repeat it. `make test` stays for a quick standalone run.
# `allocs` runs the allocation budgets without -race, where they hold.
check: lint cover allocs vuln bus-safety-test

# Every suite there is, to run at once: `make -j test-all`. They are
# independent: separate build/ outputs (build/cover.out, build/allocs.txt, build/shots,
# build/installer-test, build/udev-test, build/kded-it), unique container names, and
# tests/installer/run.sh, tests/udev/run.sh and tests/kded/run.sh take a host flock around the
# per-family package cache volumes and the image builds they share. One run of
# each script per checkout at a time; see README, Tests and quality gates.
.PHONY: test-all
test-all: check widget-test installer-test udev-test kded-it

test:
	go test -race ./...

# Statement coverage over the code under test; covercheck fails on every
# uncovered statement outside `func main` and internal/testbus.
cover:
	mkdir -p build
	go test -race -tags integration -coverpkg=./internal/...,./cmd/...,./tools/... -coverprofile=build/cover.out ./...
	go run ./tools/covercheck build/cover.out

# The allocation budgets (docs/performance.md: TestHandleAllocs and
# TestSnapshotAllocs in core, the rule, classify and usbguard ones) without
# -race: the race detector changes the counts, and the core's budgets skip
# under it, so `cover` can't be their gate. Fails if one is skipped here too.
.PHONY: allocs
allocs:
	mkdir -p build
	go test -count=1 -v -run 'Allocs$$' ./internal/... >build/allocs.txt 2>&1 || { cat build/allocs.txt; exit 1; }
	@grep -E '^(--- |ok |FAIL)' build/allocs.txt
	@if grep -q -- '--- SKIP' build/allocs.txt; then echo "allocs: a budget was skipped (build/allocs.txt)"; exit 1; fi
	@for t in TestHandleAllocs TestSnapshotAllocs; do \
		grep -q -- "^--- PASS: $$t " build/allocs.txt || { echo "allocs: $$t did not run (build/allocs.txt)"; exit 1; }; \
	done

# The bus-safety tools on this machine (tests/bus-safety): tools/bus-safety-lint
# on planted violations, tools/isolated-session's bus (nothing activatable),
# scratch directories and clean-up. It only starts buses without service
# directories.
.PHONY: bus-safety-test
bus-safety-test:
	tests/bus-safety/run.sh

# Runs every Fuzz target of every package for $(FUZZTIME).
fuzz-short:
	@set -e; for pkg in $$(go list ./...); do \
		for target in $$(go test -list '^Fuzz' $$pkg | grep '^Fuzz' || true); do \
			echo "fuzz $$pkg $$target"; \
			go test -run '^$$' -fuzz "^$$target$$" -fuzztime $(FUZZTIME) $$pkg; \
		done; \
	done

bench:
	mkdir -p build
	go test -run '^$$' -bench=. -benchmem -count=6 ./... > build/bench.txt
	@cat build/bench.txt

# Daemon profiles (docs/performance.md): the core soak test and the core
# benchmarks (and, through profile-daemon, the daemon's signal storm) with CPU, allocation, block and mutex profiles in build/prof/,
# and a `go tool pprof -top` summary of each as build/prof/*.txt.
PROF = build/prof
PROF_FLAGS = -cpuprofile $(PROF)/$(1)-cpu.prof -memprofile $(PROF)/$(1)-mem.prof \
	-blockprofile $(PROF)/$(1)-block.prof -mutexprofile $(PROF)/$(1)-mutex.prof
PPROF_TOP = go tool pprof -top -nodecount=40

profile: profile-daemon
	mkdir -p $(PROF)
	go test -count=1 -run '^TestSoak100kEvents$$' -o $(PROF)/core.test $(call PROF_FLAGS,soak) ./internal/core
	go test -count=1 -run '^$$' -bench '^BenchmarkHandle' -benchmem -o $(PROF)/core.test $(call PROF_FLAGS,handle) \
		./internal/core | tee $(PROF)/handle-bench.txt
	go test -count=1 -run '^$$' -bench '^BenchmarkSnapshot' -benchmem -o $(PROF)/core.test $(call PROF_FLAGS,snapshot) \
		./internal/core | tee $(PROF)/snapshot-bench.txt
	@set -e; bin=$(PROF)/core.test; for p in soak handle snapshot; do \
		$(PPROF_TOP) $$bin $(PROF)/$$p-cpu.prof > $(PROF)/$$p-cpu.txt; \
		$(PPROF_TOP) -sample_index=alloc_space $$bin $(PROF)/$$p-mem.prof > $(PROF)/$$p-alloc-space.txt; \
		$(PPROF_TOP) -sample_index=alloc_objects $$bin $(PROF)/$$p-mem.prof > $(PROF)/$$p-alloc-objects.txt; \
		$(PPROF_TOP) $$bin $(PROF)/$$p-block.prof > $(PROF)/$$p-block.txt; \
		$(PPROF_TOP) $$bin $(PROF)/$$p-mutex.prof > $(PROF)/$$p-mutex.txt; \
	done
	@ls $(PROF)/*.txt

# The bus-safety guard first (tools/bus-safety-lint): no bus that can
# activate services, anywhere in the checkout.
lint:
	tools/bus-safety-lint
	@unformatted="$$(gofmt -l $(GOFILES))"; if [ -n "$$unformatted" ]; then echo "gofmt: needs formatting:"; echo "$$unformatted"; exit 1; fi
	go vet ./...
	$(GOBIN)/staticcheck ./...
	$(GOBIN)/golangci-lint run
	$(GOBIN)/go-arch-lint check

vuln:
	$(GOBIN)/govulncheck ./...
	go mod verify

# Installer: fresh-system matrix in rootless podman containers (Arch, Debian, Fedora, openSUSE)
# (the udev rule it installs is tested by udev-test; `make -j test-all` runs both).
installer-test:
	tests/installer/run.sh

# KDE's "USB Device Detected" notice against the real kded and
# plasma-workspace (tests/kded), in a rootless podman container only: the bug
# (a module only unloaded comes back), the fix (kded's own autoload setting
# holds through kded's rescans and restarts), the widget's calls through
# org.kde.plasma.workspace.dbus, and install.sh on a live kded.
.PHONY: kded-it
kded-it:
	tests/kded/run.sh

# The udev rule (packaging/udev) and its boot unit: udevadm test against a fake
# sysfs tree and systemd-analyze verify, in rootless podman containers of the
# same four families plus older systemd releases (245, 249, 252).
.PHONY: udev-test
udev-test:
	tests/udev/run.sh

# The same rule on real kernels: one QEMU/KVM VM per distribution release
# (official cloud images, checksum-verified, cached in build/udev-vm/cache),
# results in build/udev-vm/results.md. Opt-in, not part of check: it needs
# /dev/kvm, qemu-system-x86_64, xorriso, socat and network, and takes about an
# hour. VM=name picks one entry, JOBS=n the VMs at once (1-3),
# ALLOW_UNAVAILABLE=1 accepts an image that cannot be fetched, and
# UDEV_VM_ARGS passes further options (tests/udev-vm/run.sh --help). Fails
# on any FAIL or ERROR, a VM without results or an unavailable image.
.PHONY: udev-vm-test
udev-vm-test:
	tests/udev-vm/run.sh $(if $(VM),--vm $(VM)) $(if $(JOBS),--jobs $(JOBS)) \
		$(if $(ALLOW_UNAVAILABLE),--allow-unavailable) $(UDEV_VM_ARGS)

# Install or remove on this machine (asks before every system change).
install:
	./install.sh

uninstall:
	./install.sh --uninstall

QMLTESTRUNNER ?= /usr/lib/qt6/bin/qmltestrunner
QMLPROFILER ?= qmlprofiler
# The widget tests never reach a bus: their session bus address leads nowhere
# (kded and the service are stand-ins there).
NO_BUS = DBUS_SESSION_BUS_ADDRESS=unix:path=/nonexistent/usb-sentinel-widget-test
SHOTS_ENV = $(NO_BUS) XDG_CONFIG_HOME=$$PWD/build/shots/xdg XDG_CACHE_HOME=$$PWD/build/shots/cache QT_QPA_PLATFORMTHEME=kde \
	QML_XHR_ALLOW_FILE_READ=1

# Widget: view-model, views, preview and button tests (offscreen), every
# tst_*.qml but tst_perf.qml: nothing here asserts wall-clock time (that is
# widget-perf). tst_buttons.qml runs again with the Plasma theme of
# widget-shots, where Plasma's buttons draw their SVG frames.
widget-test:
	@set -e; for f in widget/tests/tst_*.qml; do \
		[ "$$f" = widget/tests/tst_perf.qml ] && continue; \
		echo "qmltestrunner $$f"; \
		$(NO_BUS) QML_XHR_ALLOW_FILE_READ=1 $(QMLTESTRUNNER) -platform offscreen -input $$f; \
	done
	mkdir -p build/shots/xdg build/shots/cache && cp tools/shots/kdeglobals build/shots/xdg/
	$(SHOTS_ENV) $(QMLTESTRUNNER) -platform offscreen -input widget/tests/tst_buttons.qml

# Widget: frame budgets (docs/performance.md); meant for a quiet machine. Run
# as widget-test runs, then with the Plasma theme and Breeze Dark of
# widget-shots: only there do Plasma's buttons draw their SVG frames.
widget-perf:
	$(NO_BUS) QML_XHR_ALLOW_FILE_READ=1 $(QMLTESTRUNNER) -platform offscreen -input widget/tests/tst_perf.qml
	mkdir -p build/shots/xdg build/shots/cache && cp tools/shots/kdeglobals build/shots/xdg/
	$(SHOTS_ENV) $(QMLTESTRUNNER) -platform offscreen -input widget/tests/tst_perf.qml

# Widget: render every mockup state to build/shots/ (see README.md, Development).
widget-shots:
	mkdir -p build/shots/xdg build/shots/cache && cp tools/shots/kdeglobals build/shots/xdg/
	$(SHOTS_ENV) $(QMLTESTRUNNER) -platform offscreen -input tools/shots/shots.qml

# Widget: QML profile of the shots run (build/prof/widget.qtd) and its summary:
# the widget's own bindings and functions in build/prof/widget.txt, those of
# the Plasma and Kirigami components it uses in build/prof/widget-libs.txt.
widget-profile:
	mkdir -p $(PROF) build/shots/xdg build/shots/cache && cp tools/shots/kdeglobals build/shots/xdg/
	$(SHOTS_ENV) $(QMLPROFILER) -o $(PROF)/widget.qtd $(QMLTESTRUNNER) -platform offscreen -input tools/shots/shots.qml
	go run ./tools/qtdtop -match widget/contents/ $(PROF)/widget.qtd > $(PROF)/widget.txt
	go run ./tools/qtdtop -skip widget/contents/,QtTest/,tools/shots/ $(PROF)/widget.qtd > $(PROF)/widget-libs.txt
	@cat $(PROF)/widget.txt

# --- the daemon binary, its load and idle cost -----------------------------------

# Stamped into the binary; `usb-sentinel --version` prints it. As install.sh's
# build_version: git describe only for this checkout itself (not for a git
# work tree a tarball was unpacked in), else the VERSION file, else "dev";
# anything but [A-Za-z0-9._+-] is "dev".
VERSION ?= $(shell v=; [ -e .git ] && v=$$(git describe --tags --always --dirty 2>/dev/null); \
	[ -n "$$v" ] || { [ -f VERSION ] && IFS= read -r v <VERSION; }; \
	case "$$v" in ("" | *[!A-Za-z0-9._+-]*) v=dev ;; esac; printf '%s' "$$v")

.PHONY: build load perf

# Release build: the flags install.sh uses, plus the version stamp.
build:
	mkdir -p build
	CGO_ENABLED=0 go build -mod=vendor -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o build/usb-sentinel ./cmd/usb-sentinel

# Load (design section 12): the core soak, 1000 concurrent session API calls,
# and 10 000 USBGuard signals against the built daemon. Without -race, so the
# soak's time budget holds.
load:
	go test -count=1 -run '^TestSoak100kEvents$$' ./internal/core/
	go test -count=1 -tags integration -run '^TestConcurrentCalls1000$$' ./internal/api/
	go test -count=1 -tags integration -run '^TestSignalStorm10k$$' -v ./e2e/

# The release build as a process (docs/performance.md): its idle cost over
# one idle minute (design section 12), signal and command latency, and heap
# stability over 100 000 events. About four minutes; the times are real, so a
# busy machine shows in them (each test logs the load average).
perf:
	go test -count=1 -tags perf -run '^(TestIdleCost|TestSignalToPropertiesChangedLatency|TestHeapStableUnderSoak)$$' -v -timeout 15m ./perf/

# Daemon profile of the integration signal storm (docs/performance.md): the
# storm of TestSignalStorm10k against the daemon running inside its test
# binary (TestProfileDaemon, the profiling hook; the release build has none),
# with CPU, allocation, block and mutex profiles in build/prof/storm-*.prof and
# a `go tool pprof -top` summary of each in build/prof/storm-*.txt.
PROF ?= build/prof
PPROF_TOP ?= go tool pprof -top -nodecount=40

.PHONY: profile-daemon

profile-daemon:
	mkdir -p $(PROF)
	go test -c -tags perf -o $(PROF)/daemon.test ./cmd/usb-sentinel
	PROFILE_DAEMON=$(CURDIR)/$(PROF)/daemon.test PROFILE_DIR=$(CURDIR)/$(PROF) \
		go test -count=1 -tags 'integration perf' -run '^TestProfileSignalStorm$$' -v -timeout 10m ./e2e/
	$(PPROF_TOP) $(PROF)/daemon.test $(PROF)/storm-cpu.prof > $(PROF)/storm-cpu.txt
	$(PPROF_TOP) -sample_index=alloc_space $(PROF)/daemon.test $(PROF)/storm-mem.prof > $(PROF)/storm-alloc-space.txt
	$(PPROF_TOP) -sample_index=alloc_objects $(PROF)/daemon.test $(PROF)/storm-mem.prof > $(PROF)/storm-alloc-objects.txt
	$(PPROF_TOP) -sample_index=inuse_space $(PROF)/daemon.test $(PROF)/storm-mem.prof > $(PROF)/storm-inuse-space.txt
	$(PPROF_TOP) $(PROF)/daemon.test $(PROF)/storm-block.prof > $(PROF)/storm-block.txt
	$(PPROF_TOP) $(PROF)/daemon.test $(PROF)/storm-mutex.prof > $(PROF)/storm-mutex.txt
	@ls $(PROF)/storm-*.txt
