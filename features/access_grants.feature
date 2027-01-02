Feature: vh admin grants manages the grants of people on the database
  `vh admin grants add|list|remove|revoke` open the database directly. Each grant
  made or taken away appends one `grant_added` or `grant_removed` event with no
  initiative, made by a system actor under principal `admin-cli`. A refused
  command prints one stderr line and writes nothing. Each scenario runs on the
  leg BOARD_DB_LEG names.

  Background:
    Given a new database for the board commands
    When I run "vh admin migrate"
    And I run "vh admin grants add boss --role admin --all"
    Then the exit code is 0

  Scenario: add grants a person, creating their row, and makes an agent row a person's
    Given the agent "claude@laptop" exists
    And the initiative "trip" exists for a grant
    And the initiative "house" exists for a grant
    When I run "vh admin grants add bob --role operator --initiative trip --initiative house"
    Then the exit code is 0
    And stdout contains the text "ok grant "
    And stdout contains the text " operator initiatives house,trip to bob"
    When I run "vh admin grants add claude@laptop --role agent --tag Work --tag travel --tag work"
    Then the exit code is 0
    And the actor row "bob" is of kind "operator"
    And the actor row "claude@laptop" is of kind "operator"
    And the actor row "claude@laptop" was last seen at 1
    And the grant events are "grant_added boss admin all; grant_added bob operator initiatives house,trip; grant_added claude@laptop agent tags travel,work"

  Scenario: list shows every grant, or those of one person, as lines and as JSON
    Given the initiative "trip" exists for a grant
    When I run "vh admin grants add bob --role viewer --tag travel"
    And I run "vh admin grants add bob --role operator --initiative trip"
    And I run "vh admin grants list"
    Then the exit code is 0
    And the grant lines are "bob viewer tags travel; bob operator initiatives trip; boss admin all"
    When I run "vh admin grants list bob"
    Then the grant lines are "bob viewer tags travel; bob operator initiatives trip"
    When I run "vh admin grants list bob --json"
    Then the listed JSON grants are "bob viewer tags travel; bob operator initiatives trip"
    When I run "vh admin grants list nobody --json"
    Then the listed JSON grants are ""
    When I run "vh admin grants list nobody"
    Then the exit code is 0
    And stdout is empty
    And the grant events are "grant_added boss admin all; grant_added bob viewer tags travel; grant_added bob operator initiatives trip"

  Scenario: remove takes one grant away
    Given I run "vh admin grants add bob --role agent --tag travel"
    And I run "vh admin grants add bob --role viewer --all"
    When I remove the grant of "bob" with the role "agent"
    Then the exit code is 0
    And stdout contains the text " removed from bob"
    And the grants are "bob operator viewer all, boss operator admin all"
    And the grant events are "grant_added boss admin all; grant_added bob agent tags travel; grant_added bob viewer all; grant_removed bob agent tags travel"
    When I run "vh admin grants remove nothing"
    Then the exit code is 4
    And stderr is exactly one line containing "not found → vh admin grants list"

  Scenario: revoke takes every grant of a person away at once
    Given I run "vh admin grants add bob --role agent --tag travel"
    And I run "vh admin grants add bob --role admin --all"
    When I run "vh admin grants revoke bob"
    Then the exit code is 0
    And stdout contains the text "ok grants of bob revoked: 2"
    And the grants are "boss operator admin all"
    And the grant events are "grant_added boss admin all; grant_added bob agent tags travel; grant_added bob admin all; grant_removed bob agent tags travel; grant_removed bob admin all"
    When I run "vh admin grants revoke bob"
    Then stdout contains the text "ok grants of bob revoked: 0"
    When I run "vh admin grants revoke nobody"
    Then the exit code is 4
    And stderr is exactly one line containing "not found → vh admin grants list"

  Scenario Outline: a refused command writes nothing: <case>
    Given the agent "claude@laptop" exists
    And the access data is remembered
    When I run "<command>"
    Then the exit code is <code>
    And stdout is empty
    And stderr is exactly one line containing "<says>"
    And the access data is unchanged

    Examples:
      | case                 | command                                                  | code | says                             |
      | an unknown role      | vh admin grants add bob --role root --all                | 2    | is not viewer, agent, operator   |
      | admin without --all  | vh admin grants add claude@laptop --role admin --tag ops | 2    | an admin grant takes --all       |
      | no scope             | vh admin grants add bob --role agent                     | 2    | a grant needs a scope            |
      | two kinds of scope   | vh admin grants add bob --role agent --all --tag ops     | 2    | one kind of scope                |
      | an unknown initiative | vh admin grants add bob --role agent --initiative nowhere | 4   | not found → vh init ls        |
      | a bad tag            | vh admin grants add bob --role agent --tag no!           | 2    | must match                       |
      | a bad handle         | vh admin grants add hhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhh --role agent --all | 2 | a handle is at most 100 characters |

  Scenario: removing the last admin grant is refused and writes nothing
    Given the access data is remembered
    When I remove the grant of "boss" with the role "admin"
    Then the exit code is 6
    And stdout is empty
    And stderr is exactly one line containing "the last admin grant stays"
    And the access data is unchanged

  Scenario: revoking the last admin is refused and writes nothing
    Given I run "vh admin grants add boss --role viewer --all"
    And the access data is remembered
    When I run "vh admin grants revoke boss"
    Then the exit code is 6
    And stdout is empty
    And stderr is exactly one line containing "the last admin grant stays"
    And the access data is unchanged
