@auth
Feature: Signing in
  A new server is claimed with the one-time setup code it starts with.
  After that, people sign in and tools send a personal or application
  token; what each may do comes from their roles.

  Scenario: The first administrator sets up with the setup code
    Given a running SpaceWeave server nobody has set up
    When an anonymous client sends "GET" to "/api/v1/setup"
    Then the response has HTTP status 200
    When someone sets it up with the code "WRONG-CODE-WRONG-CODE"
    Then the response is a 422 problem "invalid-input"
    When someone sets it up with the setup code
    Then the response has HTTP status 201
    And the response signs the browser in
    When someone sets it up with the setup code
    Then the response is a 404 problem "not-found"

  Scenario Outline: Nothing but sign-in is open without credentials
    Given a running SpaceWeave server
    When an anonymous client sends "GET" to "<path>"
    Then the response is a 401 problem "unauthorized"
    And the response challenges for a bearer credential

    Examples:
      | path                          |
      | /api/v1/info                  |
      | /api/v1/me                    |
      | /api/info                     |
      | /operator/v1/runtime          |
      | /generated/catalog.json       |
      | /%67enerated/catalog.json     |
      | /generated%2Fcatalog.json     |
      | /GENERATED/catalog.json       |
      | //generated/catalog.json      |
      | /index.html                   |

  Scenario Outline: Health and the sign-in pages are open
    Given a running SpaceWeave server
    When an anonymous client sends "GET" to "<path>"
    Then the response has HTTP status 200

    Examples:
      | path                     |
      | /healthz                 |
      | /api/v1/sign-in-options  |
      | /login.html              |
      | /setup.html              |
      | /accept.html             |
      | /js/auth/main.js         |
      | /admin.css               |

  Scenario: A browser that isn't signed in is sent to sign in
    Given a running SpaceWeave server
    When a browser that isn't signed in opens "/admin.html"
    Then the response sends the browser to sign in

  Scenario: Roles decide what a person may do
    Given a running SpaceWeave server
    When a "viewer" client sends "GET" to "/api/v1/floorplans"
    Then the response has HTTP status 200
    When a "viewer" client sends guarded JSON '{}' to "/api/v1/floorplans/missing/reject"
    Then the response is a 403 problem "forbidden"
    When an "editor" client sends guarded JSON '{}' to "/api/v1/floorplans/missing/reject"
    Then the response is a 404 problem "not-found"
    When an "editor" client sends "GET" to "/operator/v1/users"
    Then the response is a 403 problem "forbidden"
    When an "editor" client sends "GET" to "/operator/v1/identity-providers"
    Then the response is a 403 problem "forbidden"

  Scenario: A signed-in browser's change must come from the site's own page
    Given a running SpaceWeave server
    When an "editor" session sends "POST" to "/api/v1/floorplans/missing/reject" without the X-Spaceweave header
    Then the response is a 403 problem "cross-site"

  Scenario: A revoked token stops working at once
    Given a running SpaceWeave server
    And an "editor" has revoked a token of theirs
    When a "revoked" client sends "GET" to "/api/v1/info"
    Then the response is a 401 problem "unauthorized"

  Scenario: Disabling a person ends their session
    Given a running SpaceWeave server
    When an "editor session" client sends "GET" to "/api/v1/me"
    Then the response has HTTP status 200
    When the administrator disables the "editor"
    And an "editor session" client sends "GET" to "/api/v1/me"
    Then the response is a 401 problem "unauthorized"

  Scenario: Anyone may view when the administrator allows it
    Given a running SpaceWeave server
    When the administrator turns anonymous viewing on
    And an anonymous client sends "GET" to "/api/v1/floorplans"
    Then the response has HTTP status 200
    When an "anonymous" client sends guarded JSON '{}' to "/api/v1/floorplans/missing/reject"
    Then the response is a 401 problem "unauthorized"
    When the administrator turns anonymous viewing off
    And an anonymous client sends "GET" to "/api/v1/floorplans"
    Then the response is a 401 problem "unauthorized"

  Scenario: Too many wrong passwords suspend sign-in
    Given a running SpaceWeave server
    When the administrator's password is given wrongly 10 times
    And the administrator signs in with the right password
    Then the response has HTTP status 429

  Scenario Outline: The retired shared tokens stop the server starting
    Given the server is started with "<variable>" set
    Then it refuses to start, naming "<variable>"

    Examples:
      | variable                  |
      | SPACEWEAVE_API_TOKEN      |
      | SPACEWEAVE_OPERATOR_TOKEN |
