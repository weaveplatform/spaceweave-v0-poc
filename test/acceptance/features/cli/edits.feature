@cli @product
Feature: Layout edits
  A reviewer corrects a traced layout before approving it. A saved edit is a
  working copy that leaves the floorplan in review; publishing it makes it the
  floorplan's model, approves it, and keeps the model as traced.

  Scenario: Save, then publish, an edited layout
    Given a running SpaceWeave server with separate product and operator credentials
    When the remote CLI uploads an office drawing
    Then the drawing reaches draft processing state
    When the remote CLI saves the layout with a tree added
    Then the floorplan is still a draft with a saved edit
    When the remote CLI publishes the saved edit
    Then the remote CLI reads an approved floorplan
    And the model has the tree and the traced model does not

  Scenario: A layout that cannot apply is refused
    Given a running SpaceWeave server with separate product and operator credentials
    When the remote CLI uploads an office drawing
    Then the drawing reaches draft processing state
    When the remote CLI saves the layout with a tree outside the floor
    Then the CLI exits with a runtime failure and a 422 problem
    When the remote CLI publishes the layout from an earlier version of the floorplan
    Then the CLI exits with a runtime failure and a 409 problem
