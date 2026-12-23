// Runs one part of a spec file the shard plan splits by test title (docs/ci.md "Split spec files"). E2E_PART names a
// JSON file ci/shardplan writes, { "tests": [ids], "rest": bool }: the run keeps the tests of those ids, or with `rest`
// every test but those. Without E2E_PART it keeps everything. An id is the whole title path below the file (titleId),
// and it is compared whole. Playwright refuses two tests of a file with one title path, so a test is in exactly one
// part. Its own --test-list is not used because it matches prefixes: the line of a test `Checkout` also takes every
// test of a describe `Checkout`.
// With `byFile` the ids are "<spec file> › <title>": the second opinion (ci/shardmerge -second) runs the failed tests of
// several files, and two files may each have a test of one title.
// It is a reporter because only Reporter.preprocess can leave tests out of a run by a rule of our own.
//
// It also gives the junit reporter what the next plan needs. That one drops control characters from a test's name, so
// every test gets its id as an annotation, which the report holds as a <property>. The planner reads the last property
// of that name. A test's own annotations may have its type, or a type the junit reporter writes as it (it drops
// characters from that too), so this one is appended after them, to every test, and no other counts.
import { readFileSync } from 'node:fs';
import type { FullConfig, Reporter, Suite, TestCase } from '@playwright/test/reporter';

// The name of that property, as ci/shardplan reads it.
const idProperty = 'shard-plan-title-id';

// What a JUnit file or the plan cannot hold: the characters Playwright's junit reporter drops, the two XML forbids and
// a lone surrogate. The backslash of a title that spells such an escape itself is escaped too, so no two titles have
// one id.
// eslint-disable-next-line no-control-regex
const unsafe = /[\0-\x08\x0b\x0c\x0e-\x1f\x7f-\x84\x86-\x9f\ufffe\uffff]|\p{Surrogate}|\\(?=u[0-9a-f]{4})/gu;

// What a part's ids are compared with: the title id, with `byFile` under the spec file it is in.
function partKey(test: TestCase, byFile: boolean | undefined): string {
  return byFile ? `${test.titlePath()[2]} › ${titleId(test)}` : titleId(test);
}

// The titles below the file, describes first, joined as the junit reporter names a test (the root, the project and the
// file come before them), with every unsafe character as \uXXXX.
function titleId(test: TestCase): string {
  return test.titlePath().slice(3).join(' › ').replace(unsafe, (c) => `\\u${c.charCodeAt(0).toString(16).padStart(4, '0')}`);
}

interface Part {
  tests: string[];
  rest: boolean;
  byFile?: boolean;
}

function readPart(file: string): Part {
  const part = JSON.parse(readFileSync(file, 'utf8')) as Partial<Part> | null;
  if (!Array.isArray(part?.tests) || part.tests.length === 0 || typeof part.rest !== 'boolean') {
    throw new Error(`E2E_PART: ${file} is not a part of a spec file: want { "tests": [ids], "rest": bool }`);
  }
  return { tests: part.tests, rest: part.rest, byFile: part.byFile === true };
}

export default class PartReporter implements Reporter {
  private suite: Suite | undefined;

  async preprocess({ suite, testRun }: Parameters<NonNullable<Reporter['preprocess']>>[0]): Promise<void> {
    const file = process.env.E2E_PART;
    if (!file) return;
    const part = readPart(file);
    const ids = new Set(part.tests);
    let kept = 0;
    for (const test of suite.allTests()) {
      if (ids.has(partKey(test, part.byFile)) === part.rest) testRun.exclude(test);
      else kept++;
    }
    if (kept === 0) {
      throw new Error(`E2E_PART: the part in ${file} holds no test of the spec file any more: regenerate ci/shards.json (docs/ci.md "The shard plan")`);
    }
  }

  onBegin(_config: FullConfig, suite: Suite): void {
    this.suite = suite;
  }

  // At the end, before the junit reporter's own onEnd (the config lists this one first): a test's annotations are set
  // anew each time it ends.
  onEnd(): void {
    for (const test of this.suite?.allTests() ?? []) {
      test.annotations.push({ type: idProperty, description: titleId(test) });
    }
  }

  printsToStdio(): boolean {
    return false;
  }
}
