# Development

Install the Go and Terraform versions pinned in `mise.toml`. These tools are needed to develop the provider; installed provider packages do not require them at runtime.

```sh
mise install
mise run check
```

The daily check runs formatting, module verification, vet, and provider tests. Run `mise run check:finish` before pushing or publishing for the full race-enabled tests, acceptance suite compilation, compilation, vulnerability checks, Terraform example formatting, and generated documentation. Terraform protocol tests use the shipping resource implementation with local router fixtures. Ordinary checks never require router credentials or change a live network.

The CI workflow runs `mise run check:finish` and verifies that generated documentation is committed. The release workflow builds the supported Linux and macOS architectures, produces Terraform-compatible archives and a protocol manifest, signs their checksums, and uploads versioned GitHub release assets. See [releases](releases.md).

Native UCI tests are gated by explicit test-device credentials. Physical recovery and traffic acceptance tests require an explicitly authorized router and independent wired recovery access. See [verification boundaries](testing.md).
