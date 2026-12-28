# Contributing

Contributions are welcome in any language. Maintainers write documentation, examples, diagnostics, issues, pull requests, and commit messages in English.

Keep changes focused on the documented device and firmware scope. Model resources around OpenWrt objects and terminology. Propose additional device support with evidence for that device and firmware version.

## Licenses and attribution

Contributions are provided under the project's MPL-2.0 license. Preserve copyright and license notices when adapting third-party material, and record its source and version in NOTICE. Do not copy code or documentation whose redistribution terms are unclear.

## Public information

Do not include private repository names, internal project names, hostnames, LAN addresses, SSIDs, or per-device update and verification history in public documentation, examples, diagnostics, issues, pull requests (including descriptions and comments), commit messages, or release notes. Use synthetic values such as RFC 5737 addresses in examples and fixtures. Document supported and tested firmware versions separately from any per-device history.

## Test data

Use synthetic values in fixtures and examples. Do not commit router backups, configuration exports, credentials, private keys, Terraform state, plan files, or personal network identifiers.

Tests against a router must use an explicitly authorized device (dedicated or the operator's) and explicitly documented credentials. Ask before any operation that can interrupt the network, and restore the device before finishing. Ordinary CI must not connect to a router or change a live network. A skipped hardware test is not evidence of compatibility.

## Changes

Explain the problem, the resulting behavior, and the verification performed in each pull request. Describe any unverified hardware behavior explicitly. Update documentation alongside changes to the public schema.

Before designing a change that may affect compatibility, identify the HCL, state, and installed versions that rely on the existing behavior, including local builds. Before merging, exercise the upgrade with representative HCL and state. Verify that the plan contains only the intended actions and that the upgrade preserves existing objects and settings as documented. Record the versions, results, and any limits in the pull request. Put any required migration steps in the upgrade documentation.

Run `mise install` to install the pinned Go and Terraform versions. Run `mise run check` for a daily check of formatting, module verification, vet, and provider tests. Run `mise run check:finish` before publication for the full race-enabled fixture and Terraform protocol tests, acceptance suite compilation, compilation, vulnerability checks, Terraform example formatting, and generated documentation. Ordinary checks do not require router credentials and compile the hardware acceptance suite without running it. Run `mise run acceptance` with `GLINET_ACCEPTANCE=1` against an explicitly authorized router to exercise the suite; a skipped hardware test is not evidence of compatibility. Run `mise run fuzz` to fuzz the shell and Lua string quoting, section and option validation, and firewall rule reconciliation for a short session; set `FUZZTIME` to change each run. Failing inputs are written under the package `testdata/fuzz` directory and run with the ordinary tests. Run `go tool tfplugindocs generate --provider-name glinet` after schema or example changes and commit the generated documentation. Release artifacts are built and signed by the release workflow.

The initial implementation supports Linux and macOS development environments. Additional operating systems require separate verification.
