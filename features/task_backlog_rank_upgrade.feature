@empty-database
Feature: Upgrading a database that holds tasks to backlog ranks
  A database written at schema version 18 has tasks and no backlog_rank column.
  `vh admin migrate` adds it and backfills every task to its seq times 1024, and
  the server then answers every task with that rank. Each scenario runs on the
  leg BOARD_DB_LEG names.

  Scenario: tasks written at schema version 18 are served with backlog ranks of 1024, 2048 and 3072
    Given a database at schema version 18 holding the tasks "aa-1", "aa-2" and "aa-3"
    When I run "vh admin migrate"
    Then the exit code is 0
    When I run "vh admin keys create workstation"
    And I remember the key stdout printed
    And the board server is running on a free port
    And I request GET "/api/v1/tasks" with the remembered key
    Then the response status is 200
    And the response lists the tasks "aa-1", "aa-2" and "aa-3" with backlog_rank 1024, 2048 and 3072
