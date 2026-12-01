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
