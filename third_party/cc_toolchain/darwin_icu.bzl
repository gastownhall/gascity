"""Declare local ICU headers and libraries for native Darwin cgo builds.

Use GC_BAZEL_ICU_PREFIX for a non-Homebrew ICU installation. Otherwise discover
icu4c through Homebrew, as the Go-native Makefile does. This is a local Darwin
dependency, not a hermetic distribution. Linux retains its pinned sysroot.
"""

_BUILD = """\
load("@rules_cc//cc:defs.bzl", "cc_import", "cc_library")

package(default_visibility = ["//visibility:public"])

cc_import(
    name = "icudata",
    shared_library = "lib/libicudata.dylib",
)

cc_import(
    name = "icuuc",
    shared_library = "lib/libicuuc.dylib",
    deps = [":icudata"],
)

cc_import(
    name = "icui18n",
    shared_library = "lib/libicui18n.dylib",
    deps = [":icuuc"],
)

cc_library(
    name = "icu",
    hdrs = glob(["include/unicode/**"]),
    includes = ["include"],
    deps = [":icui18n"],
)
"""

def _darwin_icu_impl(rctx):
    # Loading an unselected select branch must not require Homebrew on Linux.
    if not rctx.os.name.lower().startswith("mac"):
        rctx.file("BUILD.bazel", """\
load("@rules_cc//cc:defs.bzl", "cc_library")
cc_library(name = "icu", visibility = ["//visibility:public"])
""")
        return

    prefix = rctx.getenv("GC_BAZEL_ICU_PREFIX")
    if not prefix:
        brew = rctx.which("brew")
        if not brew:
            fail("Darwin cgo needs ICU: install Homebrew icu4c or set GC_BAZEL_ICU_PREFIX")
        result = rctx.execute([brew, "--prefix", "icu4c"])
        if result.return_code != 0:
            fail("brew --prefix icu4c failed: " + result.stderr)
        prefix = result.stdout.strip()
    if not prefix.startswith("/"):
        fail("GC_BAZEL_ICU_PREFIX must name an absolute ICU installation prefix")
    root = rctx.path(prefix)
    rctx.watch(root)
    root = root.realpath
    for header in ["regex.h", "uregex.h"]:
        if not root.get_child("include/unicode/" + header).exists:
            fail("ICU prefix %s is missing include/unicode/%s" % (prefix, header))
    rctx.watch_tree(root.get_child("include/unicode"))
    rctx.symlink(root.get_child("include"), "include")
    for library in ["icudata", "icuuc", "icui18n"]:
        path = root.get_child("lib/lib%s.dylib" % library)
        if not path.exists:
            fail("ICU prefix %s is missing lib/lib%s.dylib" % (prefix, library))
        rctx.watch(path)
        rctx.watch(path.realpath)
        rctx.symlink(path.realpath, "lib/lib%s.dylib" % library)
    rctx.file("BUILD.bazel", _BUILD)

darwin_icu = repository_rule(
    implementation = _darwin_icu_impl,
    local = True,
    configure = True,
)
