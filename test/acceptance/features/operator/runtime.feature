@operator
Feature: Operator runtime diagnostics
  Runtime diagnostics need the system.view capability, which administrators
  have and viewers don't.

  Scenario: An administrator can read runtime diagnostics
    Given a running SpaceWeave server
    When an "administrator" client sends "GET" to "/operator/v1/runtime"
    Then the response has HTTP status 200
    And runtime diagnostics identify the tracer and worker concurrency
    And runtime diagnostics report the blob store without a local path

  Scenario: A viewer cannot read runtime diagnostics
    Given a running SpaceWeave server
    When a "viewer" client sends "GET" to "/operator/v1/runtime"
    Then the response is a 403 problem "forbidden"

  Scenario: The remote CLI reports refused operator access
    Given a running SpaceWeave server
    When the remote CLI uses a viewer's token for operator runtime
    Then the CLI exits with a runtime failure and a 403 problem

  Scenario: A viewer reads product information without operator access
    Given a running SpaceWeave server
    When a "viewer" client sends "GET" to "/api/v1/info"
    Then the response has HTTP status 200
    And the product info reports the blob store backend only

  Scenario: An administrator streams runtime readings
    Given a running SpaceWeave server
    When an "administrator" client opens the runtime resources stream
    Then the stream sends a reading with memory for data

  Scenario: A viewer cannot stream runtime readings
    Given a running SpaceWeave server
    When a "viewer" client opens the runtime resources stream
    Then the response is a 403 problem "forbidden"

  Scenario: The remote CLI prints runtime readings
    Given a running SpaceWeave server
    When the remote CLI prints 2 runtime readings
    Then the CLI printed 2 reading lines

  Scenario: The remote CLI reports a refused resources stream
    Given a running SpaceWeave server
    When the remote CLI uses a viewer's token for operator resources
    Then the CLI exits with a runtime failure and a 403 problem

  Scenario: A third stream is refused
    Given a running SpaceWeave server
    When an "administrator" client holds two runtime resources streams open
    And an "administrator" client opens the runtime resources stream
    Then the response is a 429 problem "too-many-streams"
