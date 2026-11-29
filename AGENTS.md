# Agent Notes

## Verification

This checkout can be nested under a parent Go workspace that does not include the module. Prefix Go commands with `GOWORK=off` when the `directory ... is contained in a module that is not one of the workspace modules` error appears.

- Tests: `GOWORK=off go test ./...`
- Short tests: `GOWORK=off go test ./... -short`
- Build: `GOWORK=off go build ./...`
