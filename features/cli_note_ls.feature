Feature: vh note ls lists notes and a one-word subcommand is never posted
  vh note ls and vh note list (lower case) run vh notes with the remaining
  arguments. A note whose summary is one of the words ls, list, rm, delete,
  edit, help or show, in any letter case and with or without spaces around
  it, is a mistyped subcommand: it exits 2 with the note usage line and posts
  nothing. A longer summary that starts with such a word posts as always.

  Background:
    Given a new database for the board commands
    When I run "vh admin migrate"
    And I run "vh admin keys create workstation"
    And I remember the key stdout printed
    And the board server is running on a free port
    And I run the client 'vh init add aa "First one"' as actor "claude@laptop"
    And 2 tasks exist in the initiative "aa" as actor "claude@laptop"
    And I run the client 'vh note "disk is full"' as actor "claude@laptop"
    And I run the client 'vh note "found it" --task aa-1' as actor "claude@laptop"
    And I run the client 'vh note "other task" --task aa-2' as actor "claude@laptop"

  Scenario: vh note ls prints what vh notes prints
    When I run the client 'vh notes' as actor "claude@laptop"
    Then the exit code is 0
    And I remember the stdout as "notes"
    When I run the client 'vh note ls' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is the remembered "notes"
    And stderr is empty

  Scenario: vh note list --task <ref> prints what vh notes --task <ref> prints
    When I run the client 'vh notes --task aa-1' as actor "claude@laptop"
    Then the exit code is 0
    And I remember the stdout as "task notes"
    When I run the client 'vh note list --task aa-1' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is the remembered "task notes"
    And stdout line 1 matches "found it"
    And stderr is empty

  Scenario Outline: a one-word subcommand summary exits 2 and posts nothing
    Given I note the counts of notes, events and actors
    When I run the client 'vh note "<summary>"' as actor "claude@laptop"
    Then the exit code is 2
    And stdout is empty
    And stderr line 1 matches "^usage: vh note "
    And the counts of notes, events and actors are unchanged
    And there are 3 notes in the database

    Examples:
      | summary |
      | LS      |
      | Rm      |
      | delete  |
      | edit    |
      | help    |

  Scenario: a summary with spaces around the word is the same one-word summary
    Given I note the counts of notes, events and actors
    When I run the client 'vh note " help "' as actor "claude@laptop"
    Then the exit code is 2
    And stdout is empty
    And stderr line 1 matches "^usage: vh note "
    And the counts of notes, events and actors are unchanged
    And there are 3 notes in the database

  Scenario: a longer summary that starts with a reserved word posts
    When I run the client 'vh note "ls output attached"' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is exactly "ok note N4 posted"
    And there are 4 notes in the database
