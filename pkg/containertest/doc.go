// Package containertest gates the tests that start containers and starts
// the PostgreSQL server, OpenTelemetry Collector and blob-store emulators they use.
//
// # Role
//
// Test support, outside the modules, for every package whose tests need
// Docker. They need a Docker daemon that runs Linux containers: GitHub's
// Windows runners have a healthy Docker that runs only Windows containers,
// so testcontainers' own health check passes and every Linux image then
// fails to start. Those tests skip there and run on Linux and on macOS with
// Docker Desktop.
//
// # Inputs
//
//   - The Docker engine that testcontainers finds, asked once per test
//     binary, within AnswerTimeout, whether it runs Linux containers.
//   - The -short flag: a short run skips every container test.
//
// # Outputs
//
//   - Collector and RunCollector start a Collector with the supplied config
//     and provide its OTLP/HTTP endpoint and log.
//   - RequireLinux, which skips a test, and CheckLinux, which returns an
//     error, when no usable engine answers.
//   - MinIO, FakeGCS and Azurite, and RunMinIO, RunFakeGCS and RunAzurite
//     for callers without a testing.T: one emulator container per caller,
//     from an image pinned by digest, removed when the caller ends. MinIO
//     is handed out only once it serves S3 requests, not merely HTTP. Each
//     image is pulled before its module starts, one pull per image at a
//     time in the process. A pull that fails moves on to the image's second
//     source, a registry serving the same digest, and when every source
//     fails the error names each registry's answer rather than the "No such
//     image" testcontainers' own pull ends in.
//   - Postgres and RunPostgres: a PostgreSQL 17 server (postgres:17-alpine
//     pinned by digest, mirror.gcr.io's copy as its second source); and
//     Removed, which proves the engine no longer has a container.
//     ResolvePostgresImage hands the same checked, digest-pinned image to a
//     harness that chooses its own database and container lifetime.
package containertest
