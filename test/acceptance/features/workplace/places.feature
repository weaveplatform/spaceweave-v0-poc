@workplace
Feature: Places
  An administrator lays out the organisation's sites, buildings and floors and
  puts floor plans on the floors. People browsing plans see each floor's
  current plan once it is approved, and only someone who may manage places
  can change them.

  Background:
    Given a running SpaceWeave server
    And the remote CLI creates the site "HQ" with the building "Tower A" and the floor "Level 1"

  Scenario: An approved plan becomes the floor's current plan
    When the remote CLI uploads an office drawing
    And the drawing reaches draft processing state
    And the remote CLI puts the floorplan on "Level 1"
    Then people browsing see "Level 1" with no current plan
    When the remote CLI makes the floorplan current on "Level 1"
    Then the CLI exits with a runtime failure and a 409 problem
    When the remote CLI approves the floorplan
    And the remote CLI makes the floorplan current on "Level 1"
    Then people browsing see "Level 1" showing the floorplan

  Scenario: A building with floors cannot be deleted
    When the remote CLI deletes the building "Tower A"
    Then the CLI exits with a runtime failure and a 409 problem
    When the remote CLI deletes the floor "Level 1"
    And the remote CLI deletes the building "Tower A"
    Then the CLI succeeds

  Scenario: A change made against an old version is refused
    When the remote CLI renames the site "HQ" to "Head office" as of version 1
    Then the CLI succeeds
    When the remote CLI renames the site "HQ" to "Main office" as of version 1
    Then the CLI exits with a runtime failure and a 409 problem

  Scenario: A viewer cannot change places
    When a "viewer" client sends "DELETE" to "/operator/v1/sites/x?basedOn=1"
    Then the response is a 403 problem "forbidden"
