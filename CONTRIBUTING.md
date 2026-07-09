# Contributing to AtlasDB

Welcome! We are excited to build this distributed SQL database together.

## Coding Style
- All code must comply with standard `go fmt` and `go vet` validation rules.
- Maintain minimal external dependencies, prioritizing standard library APIs.

## Testing Guidelines
- Run unit tests before submitting a PR:
  ```bash
  go test -v ./...
  ```
- Ensure any modifications to storage page structures, B+ Trees, or consensus layers include corresponding test coverage.

## Pull Request Process
1. Fork the repository and create your feature branch.
2. Ensure CI tests pass.
3. Submit a pull request describing the changes and referencing any related issues.
