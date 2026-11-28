Feature: Catching up from the command line, vh catchup
  vh catchup reads the notes that concern the caller (the rule of vh now, SPEC 6.5) after the caller's notes cursor,
  acknowledging them, and the answers to the caller's asks
  since its previous catch-up, with one request. It prints the line vh notes prints for each note, then the line
  vh ask --poll prints for each answer (ok A<n> answered by <actor>: <answer>), and nothing when there is nothing new.
  It exits 0, and 2 for a malformed command line.

  Background:
    Given a new database for the board commands
    When I run "vh admin migrate"
    And I run "vh admin keys create workstation"
    And I remember the key stdout printed
    And the board server is running on a free port
    And I run the client 'vh init add aa "First one"' as actor "claude@laptop"
    And 3 tasks exist in the initiative "aa" as actor "claude@laptop"

  Scenario: nothing new prints nothing and exits 0
    Given I note the counts of events and cursors
    When I run the client 'vh catchup' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is empty
    And stderr is empty
    And the counts of events and cursors changed by 0 and 0

  Scenario: notes only print one vh notes line for each note and acknowledge them
    Given I run the client 'vh note "found the cause" --task aa-1 --mention claude@laptop' as actor "codex@laptop"
    And I run the client 'vh note "registry is slow" --res host:gw1' as actor "codex@laptop"
    And I note the counts of events and cursors
    When I run the client 'vh catchup' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is:
      """
      N1  just now  codex@laptop  aa-1  found the cause
      N2  just now  codex@laptop  broadcast  [host:gw1]  registry is slow
      """
    And stderr is empty
    And the counts of events and cursors changed by 1 and 1
    And exactly 1 catchup event exists for the actor "claude@laptop"
    When I run the client 'vh notes --since last' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is empty

  Scenario: notes that do not concern the caller are not printed, those on its leased task and resource are
    Given I run the client 'vh lease start aa-1 "wiring" --res repo:x' as actor "claude@laptop"
    And I run the client 'vh note "on my task" --task aa-1' as actor "codex@laptop"
    And I run the client 'vh note "on my resource" --task aa-2 --res repo:x' as actor "codex@laptop"
    And I run the client 'vh note "on a task I do not hold" --task aa-3' as actor "codex@laptop"
    And I run the client 'vh note "to everyone"' as actor "codex@laptop"
    When I run the client 'vh catchup' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is:
      """
      N1  just now  codex@laptop  aa-1  on my task
      N2  just now  codex@laptop  aa-2  [repo:x]  on my resource
      N4  just now  codex@laptop  broadcast  to everyone
      """
    When I run the client 'vh catchup' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is empty

  Scenario: an actor with no lease sees the broadcast and not another actor's note on its own leased task
    Given I run the client 'vh lease start aa-1 "wiring"' as actor "claude@laptop"
    And I run the client 'vh note "registry is slow"' as actor "claude@laptop"
    And I run the client 'vh note "found the cause" --task aa-1' as actor "claude@laptop"
    When I run the client 'vh catchup' as actor "codex@laptop"
    Then the exit code is 0
    And stdout is exactly 'N1  just now  claude@laptop  broadcast  registry is slow'
    And stderr is empty
    When I run the client 'vh catchup --all' as actor "nik@phone"
    Then the exit code is 0
    And stdout is:
      """
      N1  just now  claude@laptop  broadcast  registry is slow
      N2  just now  claude@laptop  aa-1  found the cause
      """
    And stderr is empty

  Scenario: answers only print one ok line for each answer to my asks
    Given I run the client 'vh ask aa-1 "Which database?"' as actor "claude@laptop"
    And I run the client 'vh ask aa-1 "Which port?"' as actor "claude@laptop"
    And I run the client 'vh ask aa-1 "Not mine?"' as actor "codex@laptop"
    And I run the client 'vh answer A1 "use sqlite"' as actor "nik@phone"
    And I run the client 'vh answer A2 "8080"' as actor "nik@phone"
    And I run the client 'vh answer A3 "no"' as actor "nik@phone"
    And I note the counts of events and cursors
    When I run the client 'vh catchup' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is:
      """
      ok A1 answered by nik@phone: use sqlite
      ok A2 answered by nik@phone: 8080
      """
    And the counts of events and cursors changed by 1 and 0
    And exactly 1 catchup event exists for the actor "claude@laptop"

  Scenario: both print the note lines first and then the answer lines
    Given I run the client 'vh note "registry is slow"' as actor "codex@laptop"
    And I run the client 'vh ask aa-1 "Which database?"' as actor "claude@laptop"
    And I run the client 'vh answer A1 "use sqlite"' as actor "nik@phone"
    And I note the counts of events and cursors
    When I run the client 'vh catchup' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is:
      """
      N1  just now  codex@laptop  broadcast  registry is slow
      ok A1 answered by nik@phone: use sqlite
      """
    And the counts of events and cursors changed by 1 and 1
    And exactly 1 catchup event exists for the actor "claude@laptop"

  Scenario: a second call straight after prints nothing and writes nothing
    Given I run the client 'vh note "registry is slow"' as actor "codex@laptop"
    And I run the client 'vh ask aa-1 "Which database?"' as actor "claude@laptop"
    And I run the client 'vh answer A1 "use sqlite"' as actor "nik@phone"
    And I run the client 'vh catchup' as actor "claude@laptop"
    And I note the counts of events and cursors
    When I run the client 'vh catchup' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is empty
    And the counts of events and cursors changed by 0 and 0
    And exactly 1 catchup event exists for the actor "claude@laptop"

  Scenario: --all prints every note after the cursor, concerning or not
    Given I run the client 'vh lease start aa-1 "wiring"' as actor "claude@laptop"
    And I run the client 'vh note "on my task" --task aa-1' as actor "codex@laptop"
    And I run the client 'vh note "on a task I do not hold" --task aa-3' as actor "codex@laptop"
    When I run the client 'vh catchup --all' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is:
      """
      N1  just now  codex@laptop  aa-1  on my task
      N2  just now  codex@laptop  aa-3  on a task I do not hold
      """
    And stderr is empty

  Scenario: --json prints the response with the notes and the answers
    Given I run the client 'vh note "registry is slow"' as actor "codex@laptop"
    And I run the client 'vh ask aa-1 "Which database?"' as actor "claude@laptop"
    And I run the client 'vh answer A1 "use sqlite"' as actor "nik@phone"
    When I run the client 'vh catchup --json' as actor "claude@laptop"
    Then the exit code is 0
    And stdout JSON path "notes.0.ref" is "N1"
    And stdout JSON path "answers.0.answer" is "use sqlite"

  Scenario Outline: a malformed command line exits 2 with one usage line and sends nothing
    Given I run the client 'vh note "registry is slow"' as actor "codex@laptop"
    And I note the counts of events and cursors
    When I run the client '<command>' as actor "claude@laptop"
    Then the exit code is 2
    And stdout is empty
    And stderr is one line ending with 'usage: vh catchup [--all] [--json]'
    And the counts of events and cursors changed by 0 and 0

    Examples:
      | command               |
      | vh catchup now        |
      | vh catchup --no-such  |
