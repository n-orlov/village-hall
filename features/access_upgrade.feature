@empty-database
Feature: Upgrading a database that holds no access data
  A database written at schema version 20 knows no grant, no role of a key and
  no address of a note or a notice. `vh admin migrate` adds them: every operator
  row gets the grant `admin` with scope `all`, every key becomes `agent`,
  `delegate`, follow-me with no handle prefix, and notes and notices are
  unaddressed. Nothing else is rewritten, and the migration's Down restores the
  former schema. Each scenario runs on the leg BOARD_DB_LEG names.

  Scenario: a schema 20 database is upgraded, and taken down again
    Given a database at schema version 20 holding two operators, two agents, two keys, two notes, a notice and events
    When I run "vh admin migrate"
    Then the exit code is 0
    And the database has migrated past schema version 20
    And the two seeded operators hold "admin" with scope "all", and nobody else holds a grant
    And the two seeded keys are "agent", delegate, follow-me and have no handle prefix
    And the two seeded notes and the seeded notice are unaddressed
    And the seeded stored answer remembers no access
    And the events and every other seeded row read back unchanged
    When the database is taken down to schema version 20
    Then the database has the schema of version 20 again
    And the events and every other seeded row read back unchanged
    When I run "vh admin migrate"
    Then the exit code is 0
