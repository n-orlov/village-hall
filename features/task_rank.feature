Feature: Where a new task stands in its initiative's backlog
  A task's backlog_rank orders its initiative's hand-ordered backlog, lowest first.
  A new task is always last in its initiative: its rank is the larger of its seq
  times 1024 and the initiative's largest rank plus 1024, whatever tasks were
  ranked above it before. Each scenario runs on the leg BOARD_DB_LEG names.

  Background:
    Given a new database for the board commands
    When I run "vh admin migrate"
    And I run "vh admin keys create workstation"
    And I remember the key stdout printed
    And the board server is running on a free port
    And I create the initiative "aa" titled "First" with no tags as actor "claude@laptop"
    And I create the initiative "bb" titled "Second" with no tags as actor "claude@laptop"

  Scenario: new tasks of a fresh initiative are ranked seq times 1024
    When I create a task in "aa" titled "One" as actor "claude@laptop"
    Then the response path "backlog_rank" is "1024"
    When I create a task in "aa" titled "Two" as actor "claude@laptop"
    Then the response path "backlog_rank" is "2048"
    When I create a task in "aa" titled "Three" as actor "claude@laptop"
    Then the response path "backlog_rank" is "3072"

  Scenario: a new task lands last
    Given I create a task in "aa" titled "One" as actor "claude@laptop"
    And I create a task in "aa" titled "Two" as actor "claude@laptop"
    And I create a task in "aa" titled "Three" as actor "claude@laptop"
    And the backlog_rank of the task "aa-1" is set to 4096 in the database
    And the backlog_rank of the task "aa-2" is set to 5120 in the database
    When I create a task in "aa" titled "Four" as actor "claude@laptop"
    Then the response status is 201
    And the response path "ref" is "aa-4"
    And the response path "backlog_rank" is "6144"
    And the task "aa-4" has a backlog_rank above every other task of "aa"

  Scenario: a new task is ranked against its own initiative only
    Given I create a task in "aa" titled "One" as actor "claude@laptop"
    And the backlog_rank of the task "aa-1" is set to 90000 in the database
    When I create a task in "bb" titled "Other" as actor "claude@laptop"
    Then the response path "backlog_rank" is "1024"
