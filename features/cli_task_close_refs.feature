Feature: Closing several tasks with one vh task close
  vh task close takes one or more refs. Refs that differ only in letter case
  are one ref. With two or more left every ref is checked against the task ref
  grammar before any request; then each is closed by its own request, in the
  order given, and a failed ref does not stop the ones after it. The text form
  prints an ok line on stdout per closed ref and an error line on stderr per
  failed one, then a summary line naming the failures. The exit code is 0 when
  none failed, the code the failures share (6 for already closed, 4 for
  unknown) and 1 when they differ. A single ref behaves as it always has.

  Background:
    Given a new database for the board commands
    When I run "vh admin migrate"
    And I run "vh admin keys create workstation"
    And I remember the key stdout printed
    And the board server is running on a free port
    And I run the client 'vh init add aa "First one"' as actor "claude@laptop"
    And 3 tasks exist in the initiative "aa" as actor "claude@laptop"

  Scenario: three open refs are closed with one ok line each
    When I run the client 'vh task close aa-1 aa-2 aa-3' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is:
      """
      ok aa-1 closed (completed)
      ok aa-2 closed (completed)
      ok aa-3 closed (completed)
      """
    And stderr is empty
    When I run the client 'vh task show aa-3' as actor "claude@laptop"
    Then stdout line 1 matches "^aa-3  closed  Task 3$"

  Scenario: closable, already closed and unknown refs are reported in ref order
    Given I run the client 'vh task close aa-2' as actor "claude@laptop"
    When I run the client 'vh task close aa-1 aa-2 aa-9 aa-3' as actor "claude@laptop"
    Then the exit code is 1
    And stdout is:
      """
      ok aa-1 closed (completed)
      ok aa-3 closed (completed)
      """
    And stderr has 3 lines
    And stderr line 1 matches "^error aa-2: .* → vh task show aa-2$"
    And stderr line 2 matches "^error aa-9: .* → vh task ls$"
    And stderr line 3 matches "^error: 2 of 4 not closed: aa-2, aa-9$"
    When I run the client 'vh task show aa-3' as actor "claude@laptop"
    Then stdout line 1 matches "^aa-3  closed  Task 3$"

  Scenario: two refs that are both already closed exit 6
    Given I run the client 'vh task close aa-1 aa-2' as actor "claude@laptop"
    When I run the client 'vh task close aa-1 aa-2 aa-3' as actor "claude@laptop"
    Then the exit code is 6
    And stdout is exactly "ok aa-3 closed (completed)"
    And stderr has 3 lines
    And stderr line 1 matches "^error aa-1: .* → vh task show aa-1$"
    And stderr line 2 matches "^error aa-2: .* → vh task show aa-2$"
    And stderr line 3 matches "^error: 2 of 3 not closed: aa-1, aa-2$"

  Scenario: two refs that are both unknown exit 4
    When I run the client 'vh task close aa-8 aa-1 aa-9' as actor "claude@laptop"
    Then the exit code is 4
    And stdout is exactly "ok aa-1 closed (completed)"
    And stderr has 3 lines
    And stderr line 1 matches "^error aa-8: .* → vh task ls$"
    And stderr line 2 matches "^error aa-9: .* → vh task ls$"
    And stderr line 3 matches "^error: 2 of 3 not closed: aa-8, aa-9$"

  Scenario: a malformed ref among good ones exits 2 and closes nothing
    When I run the client 'vh task close aa-1 nonsense aa-2' as actor "claude@laptop"
    Then the exit code is 2
    And stdout is empty
    And stderr has 1 lines
    And stderr line 1 matches "^vh: .nonsense.: not a task ref"
    When I run the client 'vh task show aa-1' as actor "claude@laptop"
    Then stdout line 1 matches "^aa-1  open  Task 1$"
    When I run the client 'vh task show aa-2' as actor "claude@laptop"
    Then stdout line 1 matches "^aa-2  open  Task 2$"

  Scenario: refs equal ignoring letter case are one ref and print the single-ref line
    When I run the client 'vh task close aa-1 AA-1' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is exactly "ok task aa-1 closed"
    And stderr is empty
    And exactly 1 task_closed event exists for the task "aa-1"
    When I run the client 'vh task close board-1 BOARD-1' as actor "claude@laptop"
    Then the exit code is 4
    And stdout is empty
    And stderr is exactly one line containing "→ vh task ls"

  Scenario: --resolution dropped applies to every closed task
    When I run the client 'vh task close aa-1 aa-2 aa-3 --resolution dropped' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is:
      """
      ok aa-1 closed (dropped)
      ok aa-2 closed (dropped)
      ok aa-3 closed (dropped)
      """
    And the latest task_closed event of "aa-1" has data.resolution "dropped"
    And the latest task_closed event of "aa-2" has data.resolution "dropped"
    And the latest task_closed event of "aa-3" has data.resolution "dropped"

  Scenario: --for operator is recorded on every close
    When I run the client 'vh task close aa-1 aa-2 aa-3 --for operator' as actor "claude@laptop"
    Then the exit code is 0
    And the latest task_closed event of "aa-1" is on behalf of "operator"
    And the latest task_closed event of "aa-2" is on behalf of "operator"
    And the latest task_closed event of "aa-3" is on behalf of "operator"

  Scenario Outline: a single ref keeps its text output and exit code
    Given I run the client 'vh task close aa-2' as actor "claude@laptop"
    When I run the client '<command>' as actor "claude@laptop"
    Then the exit code is <code>
    And stdout is <stdout>
    And stderr is <stderr>

    Examples:
      | command                | code | stdout                    | stderr                                       |
      | vh task close aa-1     | 0    | exactly "ok task aa-1 closed" | empty                                    |
      | vh task close aa-2     | 6    | empty                     | exactly one line containing "→ vh task show aa-2" |
      | vh task close aa-9     | 4    | empty                     | exactly one line containing "→ vh task ls"   |
      | vh task close nonsense | 4    | empty                     | exactly one line containing "→ vh task ls"   |

  Scenario: --json with several refs prints one array in ref order and nothing on stderr
    Given I run the client 'vh task close aa-2' as actor "claude@laptop"
    When I run the client 'vh task close aa-1 aa-2 aa-9 --json' as actor "claude@laptop"
    Then the exit code is 1
    And stderr is empty
    And stdout JSON path "" has 3 items
    And stdout JSON path "0.ref" is "aa-1"
    And stdout JSON path "0.ok" is "true"
    And stdout JSON path "0.status" is "200"
    And stdout JSON path "0.task.ref" is "aa-1"
    And stdout JSON path "0.task.status" is "closed"
    And stdout JSON path "0.error" is "<nil>"
    And stdout JSON path "0.next" is "<nil>"
    And stdout JSON path "1.ref" is "aa-2"
    And stdout JSON path "1.ok" is "false"
    And stdout JSON path "1.status" is "409"
    And stdout JSON path "1.task" is "<nil>"
    And stdout JSON path "1.next" is "vh task show aa-2"
    And stdout JSON path "2.ref" is "aa-9"
    And stdout JSON path "2.ok" is "false"
    And stdout JSON path "2.status" is "404"
    And stdout JSON path "2.next" is "vh task ls"
    When I run the client 'vh task show aa-1' as actor "claude@laptop"
    Then stdout line 1 matches "^aa-1  closed  Task 1$"

  Scenario: --json with several refs that all close exits 0 with the array only
    When I run the client 'vh task close aa-1 aa-2 aa-3 --json --resolution dropped' as actor "claude@laptop"
    Then the exit code is 0
    And stderr is empty
    And stdout JSON path "" has 3 items
    And stdout JSON path "2.ref" is "aa-3"
    And stdout JSON path "2.ok" is "true"
    And stdout JSON path "2.task.ref" is "aa-3"
    And the latest task_closed event of "aa-3" has data.resolution "dropped"

  Scenario: --json with several refs that all fail as already closed exits 6
    Given I run the client 'vh task close aa-1 aa-2' as actor "claude@laptop"
    When I run the client 'vh task close aa-1 aa-2 --json' as actor "claude@laptop"
    Then the exit code is 6
    And stderr is empty
    And stdout JSON path "" has 2 items
    And stdout JSON path "1.status" is "409"

  Scenario: a malformed ref among good ones with --json exits 2 with empty stdout
    When I run the client 'vh task close aa-1 nonsense aa-2 --json' as actor "claude@laptop"
    Then the exit code is 2
    And stdout is empty
    And stderr has 1 lines
    And stderr line 1 matches "^vh: .nonsense.: not a task ref"
    When I run the client 'vh task show aa-1' as actor "claude@laptop"
    Then stdout line 1 matches "^aa-1  open  Task 1$"
    When I run the client 'vh task show aa-2' as actor "claude@laptop"
    Then stdout line 1 matches "^aa-2  open  Task 2$"

  Scenario Outline: a single ref keeps its --json output and exit code
    Given I run the client 'vh task close aa-2' as actor "claude@laptop"
    When I run the client '<command>' as actor "claude@laptop"
    Then the exit code is <code>
    And <stdout>
    And <stderr>

    Examples:
      | command                         | code | stdout                                  | stderr                                            |
      | vh task close aa-1 --json       | 0    | stdout JSON path "ref" is "aa-1"        | stderr is empty                                   |
      | vh task close aa-2 --json       | 6    | stdout is empty                         | stderr is exactly one line containing "→ vh task show aa-2" |
      | vh task close aa-9 --json       | 4    | stdout is empty                         | stderr is exactly one line containing "→ vh task ls" |
      | vh task close nonsense --json   | 4    | stdout is empty                         | stderr is exactly one line containing "→ vh task ls" |

  Scenario: several refs that get no answer have no next, in text and in --json
    When I run the client 'vh task close aa-1 aa-2' as actor "claude@laptop" against the address "http://127.0.0.1:1"
    Then the exit code is 1
    And stdout is empty
    And stderr has 3 lines
    And stderr line 1 matches "^error aa-1: server unreachable at http://127.0.0.1:1$"
    And stderr line 2 matches "^error aa-2: server unreachable at http://127.0.0.1:1$"
    And stderr line 3 matches "^error: 2 of 2 not closed: aa-1, aa-2$"
    When I run the client 'vh task close aa-1 aa-2 --json' as actor "claude@laptop" against the address "http://127.0.0.1:1"
    Then the exit code is 1
    And stderr is empty
    And stdout JSON path "" has 2 items
    And stdout JSON path "0.status" is "0"
    And stdout JSON path "0.error" is "server unreachable at http://127.0.0.1:1"
    And stdout JSON path "0.next" is "<nil>"
    And stdout JSON path "1.next" is "<nil>"

  Scenario: several refs with no API key each fail, in text and in --json, with the single-ref exit code
    When I run the client 'vh task close aa-1 aa-2' as actor "claude@laptop" with no BOARD_API_KEY
    Then the exit code is 5
    And stdout is empty
    And stderr has 3 lines
    And stderr line 1 matches "^error aa-1: VH_API_KEY is unset \(BOARD_API_KEY is also accepted\)$"
    And stderr line 2 matches "^error aa-2: VH_API_KEY is unset \(BOARD_API_KEY is also accepted\)$"
    And stderr line 3 matches "^error: 2 of 2 not closed: aa-1, aa-2$"
    When I run the client 'vh task close aa-1 AA-1 aa-3 --json' as actor "claude@laptop" with no BOARD_API_KEY
    Then the exit code is 5
    And stderr is empty
    And stdout JSON path "" has 2 items
    And stdout JSON path "0.ref" is "aa-1"
    And stdout JSON path "0.status" is "0"
    And stdout JSON path "0.error" is "VH_API_KEY is unset (BOARD_API_KEY is also accepted)"
    And stdout JSON path "1.ref" is "aa-3"
    And stdout JSON path "1.next" is "<nil>"

  Scenario: a single ref that gets no answer keeps its hint
    When I run the client 'vh task close aa-1' as actor "claude@laptop" against the address "http://127.0.0.1:1"
    Then the exit code is 1
    And stdout is empty
    And stderr is one line ending with "→ check VH_URL and that vh serve is running"
