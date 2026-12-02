Feature: Moving a task within its backlog and listing the ready ones from the command line
  vh task move <ref> --top | --bottom | --before <ref> | --after <ref> calls
  POST /api/v1/tasks/<ref>/move, prints one ok line naming the new position, or
  the task with --json. No flag or two flags is a usage error that exits 2 and
  sends nothing. A refusal prints the server's detail and the server's own next,
  a 401 of a wrong or revoked key included, and only an answer with no next gets
  the command the CLI names. Each scenario runs on the leg BOARD_DB_LEG names.

  Background:
    Given a new database for the board commands
    When I run "vh admin migrate"
    And I run "vh admin keys create workstation"
    And I remember the key stdout printed
    And the board server is running on a free port
    And I run the client 'vh init add aa "First one"' as actor "claude@laptop"
    And I run the client 'vh init add bb "Second one"' as actor "claude@laptop"
    And 4 tasks exist in the initiative "aa" as actor "claude@laptop"
    And 1 tasks exist in the initiative "bb" as actor "claude@laptop"

  Scenario: --top and --bottom put the task first and last
    When I run the client 'vh task move aa-3 --top' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is exactly 'ok task aa-3 moved to top'
    And stderr is empty
    And the backlog order of "aa" is "aa-3,aa-1,aa-2,aa-4"
    When I run the client 'vh task move aa-3 --bottom' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is exactly 'ok task aa-3 moved to bottom'
    And the backlog order of "aa" is "aa-1,aa-2,aa-4,aa-3"
    And exactly 2 task_moved event exists for the task "aa-3"

  Scenario: --before and --after put the task next to another, in either letter case
    When I run the client 'vh task move aa-4 --before aa-2' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is exactly 'ok task aa-4 moved before aa-2'
    And the backlog order of "aa" is "aa-1,aa-4,aa-2,aa-3"
    When I run the client 'vh task move AA-1 --after AA-2' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is exactly 'ok task aa-1 moved after aa-2'
    And the backlog order of "aa" is "aa-4,aa-2,aa-1,aa-3"

  Scenario: --json prints the moved task
    When I run the client 'vh task move aa-2 --json --bottom' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is one JSON object whose "ref" is "aa-2"
    And the backlog order of "aa" is "aa-1,aa-3,aa-4,aa-2"

  Scenario: no flag, two flags, a flag twice or a flag as the ref exits 2 with the usage line and changes nothing
    When I run the client 'vh task move aa-2' as actor "claude@laptop"
    Then the exit code is 2
    And stdout is empty
    And stderr is exactly one line containing "move <ref> --top|--bottom|--before <ref>|--after <ref>"
    When I run the client 'vh task move aa-2 --top --bottom' as actor "claude@laptop"
    Then the exit code is 2
    And stdout is empty
    When I run the client 'vh task move aa-2 --before aa-3 --after aa-4' as actor "claude@laptop"
    Then the exit code is 2
    When I run the client 'vh task move aa-2 --before' as actor "claude@laptop"
    Then the exit code is 2
    When I run the client 'vh task move aa-2 --top --top' as actor "claude@laptop"
    Then the exit code is 2
    And stdout is empty
    And stderr is exactly one line containing "move <ref> --top|--bottom|--before <ref>|--after <ref>"
    When I run the client 'vh task move aa-2 --before aa-1 --before aa-3' as actor "claude@laptop"
    Then the exit code is 2
    And stderr is exactly one line containing "move <ref> --top|--bottom|--before <ref>|--after <ref>"
    When I run the client 'vh task move aa-2 --before --top' as actor "claude@laptop"
    Then the exit code is 2
    And stderr is exactly one line containing "move <ref> --top|--bottom|--before <ref>|--after <ref>"
    And the backlog order of "aa" is "aa-1,aa-2,aa-3,aa-4"
    And exactly 0 task_moved event exists for the task "aa-2"

  Scenario: an anchor in another initiative is refused with the server's next
    When I run the client 'vh task move aa-2 --before bb-1' as actor "claude@laptop"
    Then the exit code is 1
    And stdout is empty
    And stderr is exactly 'task bb-1 is in initiative bb, not in aa with aa-2 → Send an anchor task of initiative aa; moving a task to another initiative (re-filing) is not supported.'
    And the backlog order of "aa" is "aa-1,aa-2,aa-3,aa-4"

  Scenario: a task that is not open exits 6 and names task show
    Given I run the client 'vh task done aa-2' as actor "claude@laptop"
    When I run the client 'vh task move aa-2 --top' as actor "claude@laptop"
    Then the exit code is 6
    And stdout is empty
    And stderr is exactly 'cannot move task aa-2: it is done → Read the task with GET /api/v1/tasks/<ref> to see its status, then send the transition that fits it.'

  Scenario: an unknown task exits 4 and names task ls
    When I run the client 'vh task move aa-9 --top' as actor "claude@laptop"
    Then the exit code is 4
    And stderr is exactly 'there is no task aa-9 → Read a task with GET /api/v1/tasks/<ref>, using a ref like <initiative>-<number> or a ULID.'

  Scenario: an unknown anchor exits 4 and an anchor that is the task exits 1, each with the server's next
    When I run the client 'vh task move aa-2 --after aa-9' as actor "claude@laptop"
    Then the exit code is 4
    And stdout is empty
    And stderr is exactly 'there is no task aa-9 → Read a task with GET /api/v1/tasks/<ref>, using a ref like <initiative>-<number> or a ULID.'
    When I run the client 'vh task move aa-2 --before aa-2' as actor "claude@laptop"
    Then the exit code is 1
    And stdout is empty
    And stderr is exactly 'task aa-2 cannot be moved before itself → Send the ref of another task of initiative aa as the anchor.'
    And the backlog order of "aa" is "aa-1,aa-2,aa-3,aa-4"

  Scenario: a done task is refused with the server's next and exit 6
    Given I run the client 'vh task done aa-3' as actor "claude@laptop"
    When I run the client 'vh task move aa-3 --bottom' as actor "claude@laptop"
    Then the exit code is 6
    And stderr is exactly 'cannot move task aa-3: it is done → Read the task with GET /api/v1/tasks/<ref> to see its status, then send the transition that fits it.'
    And exactly 0 task_moved event exists for the task "aa-3"

  Scenario: an unknown key exits 5 with the server's next, not the CLI's
    When I run the client 'vh task move aa-1 --top --json' as actor "claude@laptop" with the API key "brd_not-a-key"
    Then the exit code is 5
    And stdout is empty
    And stderr is exactly "key unknown → Send an API key as 'Authorization: Bearer <key>' and your handle as 'Board-Actor' (create a key with 'vh admin keys create <name>')."
    And the backlog order of "aa" is "aa-1,aa-2,aa-3,aa-4"

  Scenario: a revoked key exits 5 with the server's next, while another command still names VH_API_KEY
    When I run "vh admin keys revoke workstation"
    And I run the client 'vh task move aa-4 --before aa-1' as actor "claude@laptop"
    Then the exit code is 5
    And stdout is empty
    And stderr is exactly "key revoked → Send an API key as 'Authorization: Bearer <key>' and your handle as 'Board-Actor' (create a key with 'vh admin keys create <name>')."
    And neither stdout nor stderr contains the remembered key
    When I run the client 'vh task show aa-4' as actor "claude@laptop"
    Then the exit code is 5
    And stderr is exactly "key revoked → check VH_API_KEY (vh admin keys list shows which keys are active)"
    And the backlog order of "aa" is "aa-1,aa-2,aa-3,aa-4"

  Scenario: ls --ready lists in rank order after a move and leaves out a task with a live lease
    When I run the client 'vh task move aa-3 --top' as actor "claude@laptop"
    And I run the client 'vh task move aa-1 --bottom' as actor "claude@laptop"
    And I run the client 'vh task ls aa --ready --json' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is a JSON array whose refs are "aa-3,aa-2,aa-4,aa-1"
    When I run the client 'vh lease start aa-2 "working on it"' as actor "claude@laptop"
    And I run the client 'vh task ls aa --ready --json' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is a JSON array whose refs are "aa-3,aa-4,aa-1"
    When I run the client 'vh task ls aa --ready' as actor "claude@laptop"
    Then the exit code is 0
    And stdout has the line "aa-3  open  Task 3"
    And stdout has no line starting with "aa-2"

  Scenario: ls --ready combines with --tag and the initiative
    When I run the client 'vh task tag aa-4 home' as actor "claude@laptop"
    And I run the client 'vh task tag bb-1 home' as actor "claude@laptop"
    And I run the client 'vh task ls --ready --tag home --json' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is a JSON array whose refs are "aa-4,bb-1"
    When I run the client 'vh task ls bb --ready --tag home --json' as actor "claude@laptop"
    Then stdout is a JSON array whose refs are "bb-1"

  Scenario: ls --ready combines with --attention and the other filters instead of dropping them
    When I run the client 'vh ask aa-2 "Which port?" --stop' as actor "claude@laptop"
    And I run the client 'vh task ls aa --attention --json' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is a JSON array whose refs are "aa-2"
    When I run the client 'vh task ls aa --ready --json' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is a JSON array whose refs are "aa-1,aa-3,aa-4"
    When I run the client 'vh task ls aa --ready --attention' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is empty
    When I run the client 'vh task ls --ready --q "Task 3" --json' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is a JSON array whose refs are "aa-3"
    When I run the client 'vh task ls --ready --kind watch' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is empty
