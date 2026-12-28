@empty-database
Feature: Upgrading a database that holds asks to structured asks
  A database written at schema version 19 holds asks whose options are plain
  strings and whose answers are plain text. `vh admin migrate` turns each string
  option into a choice with that exact label, keeping the first of exactly equal
  labels, and the server then answers with those labels. Each scenario runs on
  the leg BOARD_DB_LEG names.

  Scenario: asks written at schema version 19 are served with their exact labels and answers
    Given a database at schema version 19 holding an open ask with string options, an open ask with a duplicate, a padded and a multi-line option, an answered ask and an open ask with only a padded option
    When I run "vh admin migrate"
    Then the exit code is 0
    When I run "vh admin keys create workstation"
    And I remember the key stdout printed
    And the board server is running on a free port
    And I request GET "/api/v1/asks?state=all" with the remembered key
    Then the response status is 200
    And the migrated ask "A1" is "open" with the options '["sqlite","postgres"]' and no answer
    And the migrated ask "A2" is "open" with the options '["yes","  no, not yet  ","first line\nsecond line","no, not yet"]' and no answer
    And the migrated ask "A3" is "answered" with the options '["yes","no"]' and the answer "yes, but not before Friday"

  Scenario: a padded option kept by the migration is picked by its exact stored label only
    Given a database at schema version 19 holding an open ask with string options, an open ask with a duplicate, a padded and a multi-line option, an answered ask and an open ask with only a padded option
    When I run "vh admin migrate"
    Then the exit code is 0
    When I run "vh admin keys create workstation"
    And I remember the key stdout printed
    And the board server is running on a free port
    And I note the rows of the asks, actors and events
    And I answer the ask "A4" with body "{'picks':['maybe later']}" as actor "operator@laptop"
    Then the response status is 422
    And the response path "next" is present
    And the ask "A4" is "open" in the database
    And the rows of the asks, actors and events are unchanged
    When I answer the ask "A4" with body "{'picks':['  maybe later  ']}" as actor "operator@laptop"
    Then the response status is 200
    And the response path "state" is "answered"
    And the response path "picks" has 1 items
    And the response path "picks.0" is "  maybe later  "
    And the response path "note" is ""
    And the response path "answer" is "Picked:   maybe later  ."
