# DiffOtter

DiffOtter is a proposed open-source code review project. Its first goal is to make the daily GitHub review workflow easier to scan and act on, with a local CLI that understands the same snapshots, findings, and rules.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/diffotter-logo-dark.svg">
  <img src="assets/diffotter-logo.svg" alt="" width="360">
</picture>

DiffOtter is in planning. The repository holds the product specifications, development roadmap, and approved logo kit.

## Project documents

| Document | What it covers |
| --- | --- |
| [Project name](docs/NAMING.md) | Selected name, CLI spelling, and initial collision checks |
| [Logo kit](assets/README.md) | Light and dark logos, monochrome artwork, favicons, and app icons. [Download ZIP](assets/diffotter-logo-kit.zip) |
| [Product requirements](docs/PRODUCT.md) | Daily workflows, priorities, and measurable ease-of-use requirements |
| [Competitive research](docs/COMPETITORS.md) | Mira, Kodus, CodeRabbit, Greptile, Qodo, Macroscope, and adjacent alternatives |
| [Roadmap](docs/ROADMAP.md) | Implementation sequence, milestones, estimates, dependencies, and exit gates |
| [Architecture](docs/ARCHITECTURE.md) | Data boundaries, review pipeline, result format, and proposed API |
| [GitHub integration spec](docs/GITHUB.md) | Setup, permissions, lifecycle events, publishing, and failure handling |
| [CLI specification](docs/CLI.md) | Command behavior, review scopes, output, and acceptance tests |
| [Evaluation plan](docs/EVALUATION.md) | Quality, usability, latency, cost, and migration benchmarks |
| [Deployment and operations plan](docs/OPERATIONS.md) | Self-hosting, privacy, failure recovery, and upgrades |
| [Contribution and release plan](CONTRIBUTING.md) | Proposed open-source license, provenance, community process, and releases |

The recommended first implementation pins a local Git snapshot and produces a versioned review result. Then integrate one GitHub repository in shadow mode alongside Mira. Add publishing after review quality, delivery reliability, and rollback have been tested. [Roadmap](docs/ROADMAP.md)

## License

DiffOtter is published under the [Apache License 2.0](LICENSE).
