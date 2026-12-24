import pageSrc from "./+page.svelte?raw";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/svelte";
import { goto } from "$app/navigation";
import { fakeRoute } from "$lib/testing/fakePage.svelte";
import { sessionRow as row } from "$lib/testing/sessionFixtures";
import { inv } from "$lib/testing/invitationFixtures";
import type { Session, SessionDetail, Me, Project } from "$lib/api";

import { ApiError } from "$lib/api";

const api = vi.hoisted(() => ({
  getMe: vi.fn(),
  signOut: vi.fn(),
  listOrganizations: vi.fn(),
  ensurePersonalOrganization: vi.fn(),
  listActivity: vi.fn(),
  getActivityCounts: vi.fn(),
  listProjects: vi.fn(),
  getSession: vi.fn(),
  listSessionEvents: vi.fn(),
  listSessionPage: vi.fn(),
  listProjectProviders: vi.fn(),
  createOrganizationProvider: vi.fn(),
  listProjectImages: vi.fn(),
  createSession: vi.fn(),
  stopSession: vi.fn(),
  markSessionRead: vi.fn(),
  getMySettings: vi.fn(),
  listUsers: vi.fn(),
  listProjectFiles: vi.fn(),
  listParticipants: vi.fn(),
  listProjectMembers: vi.fn(),
  listSessionInvitations: vi.fn(),
  // The open session's queued requests: an unmocked call made a real fetch to localhost:3000 (a refused or 404 request
  // whose abort at teardown printed AbortError, and whose latency made the run depend on the machine).
  listRequests: vi.fn(),
}));
vi.mock("$app/state", async () => ({
  page: (await import("$lib/testing/fakePage.svelte")).fakeRoute.page,
}));
vi.mock("$app/navigation", async () => {
  const { fakeRoute } = await import("$lib/testing/fakePage.svelte");
  return {
    goto: vi.fn((to: string, opts?: { replaceState?: boolean }) =>
      fakeRoute.goto(to, opts),
    ),
  };
});
vi.mock("$lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("$lib/api")>()),
  ...api,
}));
const runs = vi.hoisted(() => ({ list: vi.fn(), get: vi.fn() }));
vi.mock("$lib/api/workflowRuns", async (importOriginal) => {
  const actual = await importOriginal<typeof import("$lib/api/workflowRuns")>();
  return {
    ...actual,
    listOrganizationWorkflowRuns: runs.list,
    workflowRunsRegistry: vi.fn(() => ({
      ...actual.workflowRunsRegistry("p-1"),
      get: runs.get,
    })),
  };
});

import Harness from "$lib/testing/DashboardHarness.svelte";
import { orgSelection } from "$lib/orgSelection.svelte";
import { orgFilter } from "$lib/orgFilter.svelte";
import { newSessionAsk } from "$lib/sessionsStore.svelte";
import { NARROW_QUERY } from "$lib/narrow.svelte";
import { shell } from "$lib/shell.svelte";
import { sessionViewOptions } from "$lib/sessionViewOptions.svelte";
import { sessionSort } from "$lib/sessionSortState.svelte";

const A = "11111111-1111-4111-8111-111111111111";
const B = "22222222-2222-4222-8222-222222222222";
const C = "33333333-3333-4333-8333-333333333333";
const D = "44444444-4444-4444-8444-444444444444";

const me: Me = {
  id: "u-1",
  name: "Andrew",
  email: "a@example.com",
  avatar: "",
  roles: [{ role: "Contributor", domain: "org:o-1" }],
  multiple_organizations: false,
} as Me;

const proj = (o: Partial<Project> = {}): Project =>
  ({
    id: "p-1",
    slug: "web",
    name: "Web",
    organization_id: "o-1",
    organization_slug: "acme",
    allowed_providers: null,
    default: null,
    created_at: "",
    updated_at: "",
    ...o,
  }) as Project;

function conv(id: string, o: Partial<Session> = {}): Session {
  return {
    id,
    title: "Conv " + id.slice(0, 2),
    created_by: "u-1",
    harness: "claude-agent-sdk",
    provider_id: "prov-1",
    provider_name: "Anthropic",
    model: "claude-3-opus",
    project_id: "p-1",
    status: "running",
    summary: {
      end_reason: "",
      error_count: 0,
      errors: [],
      events: 0,
      final_answer: "",
      messages: 0,
      sub_agents: 0,
      tool_calls: 0,
      total_time_ms: 0,
      turns: 0,
      wall_time_ms: 0,
    },
    unattended: false,
    created_at: "2026-11-20T10:00:00Z",
    updated_at: "2026-11-20T10:00:00Z",
    ...o,
  } as Session;
}
const detail = (id: string, o: Partial<Session> = {}): SessionDetail => ({
  session: conv(id, o),
  messages: [],
  view: null as never,
});

/** matchMedia as the narrow query answers it (a phone). */
function phone() {
  vi.stubGlobal("matchMedia", (q: string) => ({
    matches: q === NARROW_QUERY,
    addEventListener: () => {},
    removeEventListener: () => {},
  }));
}

/** Make the tab hidden or visible and tell the page. */
function setVisibility(state: "hidden" | "visible") {
  Object.defineProperty(document, "visibilityState", {
    configurable: true,
    get: () => state,
  });
  document.dispatchEvent(new Event("visibilitychange"));
}

/** The server's per-state counts for the rows() fixture (IMM-2947): every state, as the SQL and the live view would count them. */
const COUNTS = {
  running: 1,
  queued: 0,
  idle: 1,
  waiting: 1,
  attention: 1,
  lost: 0,
  stopping: 0,
  failed: 1,
  interrupted: 0,
  stopped: 4,
};

const anthropic = {
  id: "prov-1",
  name: "Anthropic",
  accepts_temperature: false,
  models: ["claude-3-opus"],
};

beforeEach(() => {
  newSessionAsk.pending = false;
  vi.clearAllMocks();
  localStorage.clear();
  sessionSort.reset();
  sessionViewOptions.reset();
  orgSelection.clear();
  orgFilter.reset();
  fakeRoute.reset("https://huddle.test/?new=1");
  api.getMe.mockResolvedValue(me);
  api.listOrganizations.mockResolvedValue([
    { id: "o-1", slug: "acme", name: "Acme" },
  ]);
  // Refused (403): these tests are about a user with a team organization, not the first run (IMM-2737).
  api.ensurePersonalOrganization
    .mockReset()
    .mockRejectedValue(new ApiError(403));
  api.listProjects.mockResolvedValue([proj()]);
  api.listActivity.mockResolvedValue([]);
  api.getActivityCounts.mockReset().mockResolvedValue(COUNTS);
  api.listSessionInvitations.mockReset().mockResolvedValue([]);
  api.listRequests
    .mockReset()
    .mockResolvedValue({ requests: [], truncated: false });
  api.getSession.mockImplementation(
    async (_c: unknown, _p: string, id: string) => detail(id),
  );
  api.listSessionEvents.mockResolvedValue({ events: [], next_after_seq: 0 });
  api.listSessionPage.mockResolvedValue({ sessions: [] });
  api.listProjectProviders.mockResolvedValue({
    providers: [anthropic],
    default: null,
  });
  api.listProjectImages.mockResolvedValue({
    images: [
      {
        id: "s",
        name: "Stock",
        description: "",
        reference: "r",
        builtin: true,
        default: true,
        allowed_by: "",
        allowed_at: "",
      },
    ],
    default_image_id: "s",
  });
  api.createSession.mockResolvedValue(conv(D));
  api.stopSession.mockResolvedValue(detail(A, { status: "stopped" }));
  api.markSessionRead.mockResolvedValue(0);
  api.getMySettings.mockResolvedValue({
    display: { messages: true, thoughts: true, tool_uses: true, hooks: true },
    updated_at: null,
  });
  api.listUsers.mockResolvedValue([]);
  api.listParticipants.mockResolvedValue({
    participants: [
      {
        user_id: "u-me",
        role: "owner",
        state: "joined",
        invited_by: "",
        invited_at: "2026-11-20T10:00:00Z",
        joined_at: "2026-11-20T10:00:00Z",
      },
      {
        user_id: "u-bo",
        role: "participant",
        state: "joined",
        invited_by: "u-me",
        invited_at: "2026-11-20T10:00:00Z",
        joined_at: "2026-11-20T10:01:00Z",
      },
      {
        user_id: "u-cy",
        role: "participant",
        state: "invited",
        invited_by: "u-me",
        invited_at: "2026-11-20T10:00:00Z",
        joined_at: null,
      },
    ],
    you: { state: "joined", can_invite: true, can_manage: true },
  });
  api.listProjectMembers.mockResolvedValue(["u-me", "u-bo", "u-cy", "u-di"]);
  api.listProjectFiles.mockResolvedValue({
    path: "",
    truncated: false,
    entries: [
      {
        name: "notes.md",
        kind: "file",
        size: 4,
        mod_time: "2026-11-19T10:00:00Z",
      },
      { name: "docs", kind: "dir", size: 0, mod_time: "2026-11-19T10:00:00Z" },
    ],
  });
});
afterEach(() => {
  cleanup();
  orgSelection.clear();
  setVisibility("visible");
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const fourRows = () => [
  row({ id: A, title: "Idle one", status: "idle", state: "idle" }),
  row({ id: B, title: "Working one" }),
];
const openPopout = async () =>
  screen.findByRole("complementary", { name: "Sessions" });
const ready = async () => {
  const pane = await openPopout();
  await waitFor(() =>
    expect(within(pane).queryByText("Loading sessions…")).toBeNull(),
  );
  return pane;
};

// IMM-3613: on a phone, whenever the main pane would show no session, no run and no New session form the person asked
// for, the side menu shows. Each case below is a path to an empty main pane.
const settle = () => new Promise((r) => setTimeout(r, 60));

describe("a phone with nothing to show opens the side menu (IMM-3613)", () => {
  beforeEach(() => {
    // The notification bell and the label picker read over HTTP: nothing here answers them.
    vi.stubGlobal(
      "fetch",
      async () =>
        new Response("{}", {
          status: 404,
          headers: { "content-type": "application/json" },
        }),
    );
    phone();
    api.listActivity.mockResolvedValue(fourRows());
    runs.list.mockReset().mockResolvedValue({ runs: [] });
    runs.get.mockReset().mockRejectedValue(new ApiError(404));
  });

  it("bare /: the list", async () => {
    fakeRoute.reset("https://huddle.test/");
    render(Harness);
    await ready();
    await settle();
    expect(shell.pane).toBe("left");
  });

  it("bare /, organizations answer late", async () => {
    fakeRoute.reset("https://huddle.test/");
    api.listOrganizations.mockImplementation(
      () =>
        new Promise((r) =>
          setTimeout(() => r([{ id: "o-1", slug: "acme", name: "Acme" }]), 40),
        ),
    );
    render(Harness);
    await ready();
    await settle();
    expect(shell.pane).toBe("left");
  });

  it("bare /, the first run makes the personal organization first", async () => {
    fakeRoute.reset("https://huddle.test/");
    api.listOrganizations.mockResolvedValue([]);
    api.ensurePersonalOrganization
      .mockReset()
      .mockResolvedValue({
        id: "o-1",
        slug: "u-1",
        name: "Personal",
        personal: true,
      });
    render(Harness);
    await settle();
    await settle();
    expect(shell.pane).toBe("left");
  });

  it("bare /, a user in no organization", async () => {
    fakeRoute.reset("https://huddle.test/");
    api.listOrganizations.mockResolvedValue([]);
    render(Harness);
    await settle();
    await settle();
    expect(shell.pane).toBe("left");
  });

  it("a session that is gone (sign-in returned to a link whose session ended)", async () => {
    fakeRoute.reset(`https://huddle.test/?session=${B}`);
    api.listActivity.mockImplementation(
      async (_c: unknown, q: { session_id?: string }) => {
        if (q.session_id) throw new ApiError(404);
        return [];
      },
    );
    render(Harness);
    await screen.findByText(/was not found/);
    await waitFor(() => expect(shell.pane).toBe("left"));
    await settle();
    expect(shell.pane).toBe("left");
  });

  it("the first session list is empty and projects fail", async () => {
    fakeRoute.reset("https://huddle.test/");
    api.listProjects.mockRejectedValue(new Error("x"));
    render(Harness);
    await settle();
    await settle();
    expect(shell.pane).toBe("left");
  });

  it("a run that is gone", async () => {
    fakeRoute.reset("https://huddle.test/?run=r-1&run_project=p-1");
    render(Harness);
    await screen.findByText("There is no such run in this project.");
    await waitFor(() => expect(shell.pane).toBe("left"));
    expect(shell.pane).toBe("left");
  });

  it("a run that cannot be read, with none held", async () => {
    fakeRoute.reset("https://huddle.test/?run=r-1&run_project=p-1");
    runs.get.mockReset().mockRejectedValue(new ApiError(500));
    render(Harness);
    await screen.findByRole("alert");
    await waitFor(() => expect(shell.pane).toBe("left"));
  });

  it("a run that exists keeps the main pane", async () => {
    fakeRoute.reset("https://huddle.test/?run=r-1&run_project=p-1");
    runs.get.mockReset().mockReturnValue(new Promise(() => {}));
    render(Harness);
    await settle();
    expect(shell.pane).toBe("main");
  });

  it("/?new=1 keeps the form", async () => {
    fakeRoute.reset("https://huddle.test/?new=1");
    render(Harness);
    await settle();
    expect(shell.pane).toBe("main");
  });

  it("sign-in return to a bare / that goes nowhere", async () => {
    fakeRoute.reset("https://huddle.test/");
    sessionStorage.setItem("huddle.signInReturn", "/");
    render(Harness);
    await ready();
    await settle();
    expect(shell.pane).toBe("left");
  });
});
