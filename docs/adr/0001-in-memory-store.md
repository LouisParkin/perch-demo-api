# Keep Links in memory

Links live in a process-local map guarded by a mutex rather than in a database. The service exists as the demo Project for Perch, so it has to start with no dependencies, run its whole test suite in milliseconds, and return to a clean state on every restart.

## Consequences

- Links and their Visit counts are lost when the process stops.
- The service runs as a single instance; any per-client state a feature adds also lives in that one process.
