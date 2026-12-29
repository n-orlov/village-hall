Feature: The agent protocol, vh help agent
  An agent reads the rules of working with the board from the binary itself:
  vh help agent prints a short cheat sheet headed with its version, records
  that the actor has read it, and prints even when no server can be reached.

  Background:
    Given a new database for the board commands
    When I run "vh admin migrate"
    And I run "vh admin keys create workstation"
    And I remember the key stdout printed
    And the board server is running on a free port

  Scenario: every command and flag the text names exists in the CLI command tree
    When I run the client 'vh help agent' as actor "claude@laptop"
    Then the exit code is 0
    And stderr is empty
    And stdout line 1 matches "^vh protocol v8$"
    And the stdout text names at least 5 commands
    And every board command and flag the stdout text names exists in the command tree
    When I run the client 'vh help agent --version' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is exactly "8"

  Scenario: protocol v8 is written around the shortcuts, keeps the v3 rules and asks for task tags
    When I run the client 'vh help agent' as actor "claude@laptop"
    Then the exit code is 0
    And stdout line 1 matches "^vh protocol v8$"
    And the stdout text names the command 'vh start <task> "<intent>" --res host-a --ttl 2h'
    And the stdout text names the command 'vh new <slug> "<title>" --start "<intent>"'
    And the stdout text names the command 'vh ping "<progress>"'
    And the stdout text names the command 'vh finish "<outcome>" --done'
    And the stdout text names the command 'vh block <task> "<question>"'
    And the stdout text names the command 'vh catchup'
    And the stdout text names the command 'vh now --resources host-a'
    And the stdout text names the command 'vh task done <ref>'
    And the stdout text names the command 'vh task reopen <ref>'
    And the stdout text names the command 'vh lease ack L5'
    And the stdout text names the command 'vh task done --force'
    And the stdout text names the command 'vh task add'
    And stdout has the line "  Tag each task you create by topic (`--tag t` on `vh new`, `vh task add`); skip initiative tags."

  Scenario: protocol v8 describes notices: post, renew, end with an outcome, read notices at check-in
    When I run the client 'vh help agent' as actor "claude@laptop"
    Then the exit code is 0
    And stdout line 1 matches "^vh protocol v8$"
    And the stdout text names the command 'vh start <task> "<what, until>" --notice'
    And the stdout text names the command 'vh ping'
    And the stdout text names the command 'vh finish <task> "<outcome>"'
    And the stdout text names the command 'vh now'
    And stdout has the line "NOTICES: a broadcast that every agent and view sees until it ends or expires"
    And every board command and flag the stdout text names exists in the command tree

  Scenario: protocol v8 names the six check-in points by their commands
    When I run the client 'vh help agent' as actor "claude@laptop"
    Then the exit code is 0
    And stdout line 1 matches "^vh protocol v8$"
    And the stdout text names the command 'vh now'
    And the stdout text names the command 'vh task ls --q "<keywords>"'
    And the stdout text names the command 'vh lease renew <task> --ttl 30m --intent "waiting on <what>"'
    And the stdout text names the command 'vh block'
    And the stdout text names the command 'vh finish "paused: <where; next step>"'
    And the stdout text names the command 'vh start <task> "<what, until>" --notice'
    And the stdout text names the command 'vh catchup --all'
    And every board command and flag the stdout text names exists in the command tree

  Scenario: the text names vh task move and vh task ls --ready, which exist in the command tree
    When I run the client 'vh help agent' as actor "claude@laptop"
    Then the exit code is 0
    And the stdout text names the command 'vh task move <ref> --top'
    And the stdout text names the command 'vh task ls --ready'
    And the stdout text names the command 'vh task ls --q "<keywords>"'
    And stdout has the line "  in backlog order; `vh task move <ref> --top` (or --bottom, --before <ref>, --after <ref>) reorders"
    And every board command and flag the stdout text names exists in the command tree

  Scenario: reading the text records protocol_seen through the actors endpoint
    Then there is no actor row for "claude@laptop"
    When I run the client 'vh help agent --version' as actor "claude@laptop"
    Then there is no actor row for "claude@laptop"
    When I run the client 'vh help agent' as actor "claude@laptop"
    Then the exit code is 0
    And the protocol_seen of the actor "claude@laptop" is 8
    When I record protocol version 9 as read as actor "claude@laptop" through the API
    Then the response status is 200
    And the response field "actor" is "claude@laptop"
    And the response field "protocol_seen" is "9"
    When I run the client 'vh help agent' as actor "claude@laptop"
    Then the protocol_seen of the actor "claude@laptop" is 9
    When I record protocol version -1 as read as actor "claude@laptop" through the API
    Then the response status is 400
    And the problem has a next field containing "version"

  Scenario: the text still prints when the server cannot be reached
    When I run the client 'vh help agent' as actor "claude@laptop" against the address "http://127.0.0.1:1"
    Then the exit code is 0
    And stderr is empty
    And stdout line 1 matches "^vh protocol v8$"
    And every board command and flag the stdout text names exists in the command tree

  Scenario: protocol v8 names closing several tasks in one call
    When I run the client 'vh help agent' as actor "claude@laptop"
    Then the exit code is 0
    And stdout line 1 matches "^vh protocol v8$"
    And the stdout text names the command 'vh task close <ref> <ref> --for operator'
    And the stdout text names the command 'vh task close <ref> --for operator'
    And every board command and flag the stdout text names exists in the command tree

  Scenario: protocol v8 names listing notes with vh note ls
    When I run the client 'vh help agent' as actor "claude@laptop"
    Then the exit code is 0
    And stdout line 1 matches "^vh protocol v8$"
    And the stdout text names the command 'vh note ls'
    And the stdout text names the command 'vh note show N7'
    And every board command and flag the stdout text names exists in the command tree

  Scenario: protocol v8 teaches an agent to ask with options a person can pick
    When I run the client 'vh help agent' as actor "claude@laptop"
    Then the exit code is 0
    And stdout line 1 matches "^vh protocol v8$"
    And stdout has the line "ASKING WELL, with `vh block` or `vh ask`"
    And stdout has the line "  For a decision give 2 to 4 `--option`s, each with a one-line `--desc` naming its trade-off, and no"
    And stdout has the line '  "Other": the person can always write a note. `--recommend` the one you prefer, with the reason in'
    And stdout has the line "  its description; one only, unless `--multi`. `--multi` when options do not exclude each other."
    And stdout has the line "  The question is one sentence; long context goes in `--details` as Markdown (a file, or -)."
    And stdout has the line "  Read the picks and the note in the answer: a note can qualify or override the picks."
    And every board command and flag the stdout text names exists in the command tree
