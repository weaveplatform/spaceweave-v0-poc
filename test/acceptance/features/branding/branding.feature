@branding
Feature: Branding
  A brand configured in spaceweave.yaml is what the page shows until an
  administrator changes it; their edits override it until they reset. The
  page reads the brand through the product API, and only someone who may
  manage branding can change it.

  Background:
    Given a running SpaceWeave server with the Acme brand configured

  Scenario: The configured brand reaches the page
    When a "viewer" client sends "GET" to "/api/v1/branding"
    Then the response has HTTP status 200
    And the brand is "Acme Spaces" from "config"
    When a "viewer" client sends "GET" to "/api/v1/branding/theme.css"
    Then the response has HTTP status 200
    And the response header "Content-Type" is "text/css; charset=utf-8"
    And the response body contains ':root[data-theme-name="acme-light"]'
    And the response body contains "--accent: #0a7d5a;"

  Scenario: An uploaded SVG logo cannot run script
    When the page loads the brand's full logo
    Then the response has HTTP status 200
    And the response header "Content-Type" is "image/svg+xml"
    And the response header "Content-Security-Policy" starts with "sandbox"
    And the response header "X-Content-Type-Options" is "nosniff"
    And the response header "Cache-Control" starts with "public, max-age=31536000, immutable"

  Scenario: An operator's edit overrides the configuration until reset
    When an "administrator" client saves the brand '{"name":"Acme Workplace","themes":[{"id":"acme-light","title":"Acme light","mode":"light","tokens":{"accent":"#123456"}}],"defaultLight":"acme-light"}'
    Then the response has HTTP status 200
    And the brand is "Acme Workplace" from "edited"
    When a "viewer" client sends "GET" to "/api/v1/branding/theme.css"
    Then the response body contains "--accent: #123456;"
    When an "administrator" client sends "DELETE" to "/operator/v1/branding"
    Then the response has HTTP status 200
    And the brand is "Acme Spaces" from "config"

  Scenario: A change made against an old version is refused
    When an "administrator" client saves the brand '{"name":"First"}'
    And an "administrator" client saves the brand '{"name":"Second"}' against the version before
    Then the response is a 409 problem "state-conflict"

  Scenario: A colour that is not a colour is refused
    When an "administrator" client saves the brand '{"themes":[{"id":"x","title":"X","mode":"light","tokens":{"accent":"red;}body{display:none"}}]}'
    Then the response is a 422 problem "invalid-input"

  Scenario: A viewer cannot change the brand
    When a "viewer" client sends "DELETE" to "/operator/v1/branding"
    Then the response is a 403 problem "forbidden"
    When a "viewer" client sends "GET" to "/api/v1/branding"
    Then the brand is "Acme Spaces" from "config"
