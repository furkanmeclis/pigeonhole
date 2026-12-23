export default {
  lang: "en",
  og: "en_GB",
  self: "English",
  ids: { audiences: "who-its-for", approval: "approval", rules: "rules", safety: "safety", install: "install" },
  nav: {
    label: "Main menu",
    home: "Pigeonhole home",
    audiences: "Who it’s for",
    safety: "Safety",
    install: "Install",
    skip: "Skip to content",
    theme: "Dark theme",
  },

  home: {
    title: "Pigeonhole: your agent sees only the WhatsApp chats you open",
    description:
      "Let Claude Code, Codex, Cursor, OpenCode and Claude Desktop read and answer only the WhatsApp chats you choose. An open-source app that runs on your Mac.",
    h1: ["Customers write on WhatsApp,", "your agent gets it done."],
    lead: "It sees only the chats you open. Everything else stays shut.",
    watch: "Watch how it works",
  },

  rack: {
    label: "Your WhatsApp chats",
    hint: "Open a pigeonhole and the agent sees that chat only.",
    seen: "What the agent gets back",
    open: ["bugs"],
    chats: [
      { id: "bugs", name: "Bug reports", text: "The Continue button does nothing, Android 14." },
      { id: "family", name: "Family", text: "Are you two coming for dinner?" },
      { id: "dealers", name: "Dealer orders", text: "Could I get a price for 40 boxes of A4?" },
      { id: "bank", name: "Bank", text: "Your code is 000000. Don’t share it." },
      { id: "support", name: "Support line", text: "My parcel arrived broken, I want a refund." },
      { id: "football", name: "Football", text: "Tuesday at nine, we’re one player short." },
      { id: "bakery", name: "Bakery orders", text: "Two trays of börek at ten tomorrow." },
      { id: "school", name: "Class 3B", text: "Who can bring a cake on Friday?" },
    ],
    status: {
      some: "Open: {open}. Shut: {shut}.",
      none: "Nothing is open, so the agent sees nothing.",
      all: "All of them are open. Now the agent reads your bank code, too.",
    },
  },

  requests: {
    h2: "Which message looks like yours?",
    note: "44 seconds each, clear on mute. The people, numbers and messages are invented.",
    tabs: "Example messages",
    play: "Play the video",
    chapters: "Steps in the video",
    download: "Download the video",
    video: "{more}: walkthrough video",
    voice: "Voice message, {length}",
  },

  steps: ["Create a project", "Choose the chats", "Connect the agent", "You approve it", "The agent gets to work"],

  approval: {
    h2: "Every agent has to ask you first",
    lead: "The request opens on your Mac. Until you press Approve, the agent can’t read a single message.",
    alt: "Approval dialog: the requesting program and its signature, the matching code, the chosen project, permission to send and how long access lasts",
    notes: [
      ["Who is asking?", "You see the program’s path and signature. The code has to match the one the agent shows."],
      ["What will it see?", "Only the chats in the projects you pick."],
      ["May it write?", "It can only read until you say so."],
      ["For how long?", "From an hour to a year, or with no limit."],
    ],
  },

  rules: {
    h2: "Flip a setting and the agent gets a different answer",
    label: "Pigeonhole settings",
    switches: [
      { id: "mask", on: true, name: "Mask sensitive data", hint: "IBANs, Turkish ID and card numbers. Off by default." },
      { id: "write", on: true, name: "Allow sending", hint: "When off, the agent only reads." },
      { id: "quiet", on: false, name: "Quiet hours", hint: "Sending opens only at the hours you choose." },
      { id: "stop", on: false, name: "Stop all sending", hint: "One click in the menu bar, for every agent." },
    ],
    customer: "The customer writes",
    reads: "The agent reads",
    replies: "The agent answers",
    message: "My parcel arrived broken, I want a refund. IBAN:",
    iban: "TR47 0000 0000 0000 0000 0000 00",
    answer: "Sorry about that. Your return is open: D-1042.",
    results: {
      sent: { code: "", text: "Sent. The customer sees it on WhatsApp." },
      write: { code: "read-only agent", text: "Not sent. This agent can only read." },
      quiet: { code: "Sending is paused by quiet hours until 09:00 …", text: "Not sent. Sending opens at 09:00." },
      stop: { code: "Sending is paused by the owner (kill switch) …", text: "Not sent. No agent can send until you resume." },
    },
    facts: [
      ["Rate limits always apply", "6 sends a minute per agent, 20 an hour per chat, 200 a day in all."],
      ["Every request is logged", "Reads, sends and refusals. The log can’t be deleted from the app."],
      ["Access can run out", "When the time is up, the agent’s access is revoked."],
      ["Keywords can alert you", "Turn it on and “urgent” in a message sends you a notification."],
    ],
  },

  data: {
    h2: "What stays on your Mac, and what leaves it",
    stays: {
      h3: "Stays on your Mac",
      rows: [
        ["Chats in a project", "Kept for 30 days, or as long as you set."],
        ["The activity log", "Kept for 90 days."],
        ["Text from voice messages", "Made on your Mac, so no file is uploaded."],
        ["The app itself", "Has no server and listens on `127.0.0.1` only."],
      ],
    },
    leaves: {
      h3: "Leaves it",
      body: "The messages an agent reads go to its AI provider, under that provider’s terms. The app looks for a new version on GitHub every 6 hours and sends nothing from your chats.",
    },
    dropped: {
      h3: "Never stored",
      body: "Chats you haven’t added are dropped before they are saved.",
    },
  },

  others: {
    h2: "The same door opens for other work",
    rows: [
      ["Building managers", "The lift in block B is stuck.", "Logs the fault and tells the service group."],
      ["Repair services", "Boiler shows E04, same address.", "Looks up the code and offers a slot."],
      ["Courses and teachers", "Can we move Thursday’s lesson?", "Checks the calendar and offers free times."],
      ["Event organisers", "How many seats are at our table?", "Checks the guest list and answers."],
      ["Clubs and volunteers", "I can come on Saturday too.", "Adds the name and sends the time."],
    ],
    note: "Pigeonhole opens the chat. For calendars and sheets, the agent uses its own tools.",
  },

  risk: {
    h2: "This is not an official WhatsApp client",
    body: [
      "WhatsApp doesn’t allow automated or unofficial clients. Your number could be limited or banned.",
      "Don’t link a number you can’t afford to lose, and never send bulk messages. Tell the people whose chats you open.",
    ],
  },

  install: {
    released: { h2: "Download Pigeonhole", state: "Version {version} is out." },
    unreleased: {
      h2: "Install Pigeonhole",
      state: "The first version is not released yet.",
      body: "The downloads will be here once it is. Until then, you can build it from source.",
      button: "Open GitHub Releases",
    },
    changes: "What’s in this version",
    files: { silicon: "macOS, Apple Silicon", intel: "macOS, Intel", windows: "Windows 10 and 11" },
    hints: [
      ["Which Mac?", "Open About This Mac in the Apple menu. If it says Chip, choose Apple Silicon. If it says Processor, choose Intel."],
      ["On a Mac", "Open the DMG and drag Pigeonhole into Applications. It needs macOS 13 or later."],
      ["On Windows", "The installer isn’t code-signed, so SmartScreen may warn you. If you downloaded it here, choose More info, then Run anyway."],
    ],
    build: "Build from source",
    needs: "Needs macOS 13 or later, Xcode Command Line Tools, Go 1.26, Rust, Node.js 22 and pnpm.",
    copy: "Copy",
    copied: "Copied",
    clients: {
      caption: "After you press Connect",
      rows: [
        ["Claude Code", "Type `/mcp`, select pigeonhole, choose Authenticate"],
        ["Codex", "`codex mcp login pigeonhole`"],
        ["OpenCode", "`opencode mcp auth pigeonhole`"],
        ["Cursor", "Open MCP in Cursor Settings and sign in"],
        ["Claude Desktop", "Quit it and open it again"],
      ],
      other: "Address for any other MCP app: `http://127.0.0.1:47821/mcp`",
    },
  },

  changelog: {
    slug: "changelog",
    name: "Changelog",
    title: "Pigeonhole changelog: what changed in each version",
    description: "What was added, changed and fixed in every version of Pigeonhole: the highlights and the full list.",
    lead: "What was added, changed and fixed in each version.",
    release: "This release on GitHub",
    untranslated: "The notes for this version are not translated yet, so they are in English for now.",
    none: "No version is released yet. The notes for the first one will be here.",
  },

  footer: {
    tagline: "Many agents, one guarded door.",
    pages: "Who it’s for",
    project: "Project",
    releases: "Releases",
    security: "Report a vulnerability",
    license: "GPL-3.0 licence",
    legal:
      "Pigeonhole is not affiliated with WhatsApp or Meta. The names WhatsApp, Claude, Codex, Cursor and OpenCode belong to their owners.",
    privacy: "This site sets no cookies and does not track you.",
  },

  audience: {
    flow: "Five steps from setup to the first reply",
    setting: "Suggested setting",
    prompt: "Tell the agent this",
    copy: "Copy the prompt",
    copied: "Copied",
    more: "What else the same setup handles",
    limits: "Know this first",
    next: "Other work",
    alt: {
      project: "New project dialog with the project name typed in",
      chats: "Add a group dialog: one group added, the other chats still shut",
      connect: "Connect an agent dialog: {client} was added",
      approve: "Approval dialog: project chosen, sending allowed",
    },
    shots: {
      activity: "Activity page: every request the agent read, tried and sent, listed by time",
      quiet: "Quiet hours setting: weekdays from 09:00 to 18:00, with the queue on",
      masking: "Privacy setting: IBAN, Turkish ID number and card number are hidden",
      transcribe: "Voice and video transcription: whisper-cli, ffmpeg and the small model are ready",
      projects: "Projects page: three projects for three clients, with cursor connected to one",
    },
    did: { read: "Read the message", sent: "Sent the reply", tried: "Asked for another client’s chat" },
  },

  audiences: {
    developers: {
      slug: "developers",
      name: "Developers",
      more: "Step by step for developers",
      tab: "The Continue button does nothing.",
      title: "Pigeonhole for developers: let your agent watch the bug group",
      description: "Claude Code, Codex, Cursor, OpenCode or Claude Desktop reads the bug in your client’s WhatsApp group, fixes it in the code and replies there.",
      h1: "Let your agent watch the client’s bug group.",
      lead: "Claude Code, Codex, Cursor, OpenCode or Claude Desktop reads the bug, fixes it in your code and replies in the same group.",
      steps: [
        "Name it after the client or the app.",
        "Add the group where bugs are reported. Your family group is on the list too, but it stays shut.",
        "Press Connect next to Claude Code, then type `/mcp` in Claude Code and sign in.",
        "If the code matches the one in your terminal, pick the project, allow sending and approve.",
        "It reads the bug, fixes it, runs the tests and posts the result.",
      ],
      setting: {
        title: "Read what it did in the log",
        body: "Everything it reads, sends or is refused lands on the Activity page. The log can’t be deleted from the app.",
        shot: "activity",
        tips: ["Leave sending off on day one and let it read.", "Add keyword alerts for “urgent” and “crash”."],
      },
      prompt:
        "Watch the bug group. When a new bug comes in, reproduce it in the repo, fix it and run the tests. Show me the reply before you post it.",
      uses: [
        ["Staging is down again.", "Reads the logs and tells the team why."],
        ["I sent a screenshot, have a look.", "Opens the image and finds that screen in the code."],
        ["When is 2.5 coming out?", "Checks the release notes and answers."],
      ],
      limits: [
        "Pigeonhole never touches your code. Access to the repo comes from the agent’s own app.",
        "Everyone who writes in the group is read by the agent. Let them know.",
        "The agent listens while you keep its session open. Close it and it stops.",
      ],
    },
    sales: {
      slug: "sales",
      name: "Sales teams",
      more: "Step by step for sales teams",
      tab: "A price for 40 boxes, please?",
      title: "Pigeonhole for sales teams: answer price requests while you’re busy",
      description: "Your agent answers price and order messages on WhatsApp from your own price list, and adds confirmed orders to your sheet.",
      h1: "Don’t make a price request wait for your meeting to end.",
      lead: "The agent answers from your price list and adds confirmed orders to your sheet.",
      steps: [
        "Open one for wholesale, one for retail, or one per region.",
        "Type the customer’s number, or add your dealer group from the list.",
        "Press Connect next to Claude Desktop, then quit it and open it again.",
        "Pick the project, allow sending and approve.",
        "It finds the price, writes the quote and records the order.",
      ],
      setting: {
        title: "No quotes at midnight",
        body: "Quiet hours tie sending to a weekly schedule. With the queue on, a reply written at night goes out in the morning.",
        shot: "quiet",
        tips: ["You can cancel a queued reply before it goes out.", "A reply that can’t go out within 72 hours expires."],
      },
      prompt:
        "Answer dealer messages from price-list.xlsx. If someone asks for a discount or a product that isn’t listed, don’t answer; ask me. Add confirmed orders to orders.xlsx.",
      uses: [
        ["Is last week’s quote still good?", "Finds the old message, checks the date and answers."],
        ["Has my order shipped?", "Checks your shipping list and sends the tracking number."],
        ["Do you have a catalogue?", "Sends the PDF to the chat."],
      ],
      limits: [
        "It is not a bulk-messaging tool. The default limit for the whole account is 200 sends a day.",
        "An agent can quote the wrong price. Keep sending off at first and send the drafts yourself.",
        "The agent answers while you keep its session open. Close it and it stops.",
      ],
    },
    support: {
      slug: "support",
      name: "Support teams",
      more: "Step by step for support teams",
      tab: "My parcel arrived broken, I want a refund.",
      title: "Pigeonhole for support teams: read the request, not the IBAN",
      description: "Your support agent reads and answers WhatsApp requests. With masking on, IBANs, Turkish ID numbers and card numbers in the text are hidden.",
      h1: "Let the agent read the request, not the IBAN.",
      lead: "With masking on, the agent sees [IBAN] instead. The customer’s original message stays in your WhatsApp.",
      steps: [
        "Open one for your support line.",
        "Add the support group. If customers write one by one, add their numbers.",
        "Press Connect next to Codex, then run `codex mcp login pigeonhole` in a terminal.",
        "If the codes match, pick the project, allow sending and approve.",
        "It reads the request, opens a ticket and sends the number.",
      ],
      setting: {
        title: "Turn masking on first",
        body: "It is off by default. You’ll find it in Settings under Privacy, where you can add phone numbers and e-mail addresses.",
        shot: "masking",
        tips: ["If the setting can’t be read, Pigeonhole masks everything.", "The log records how many values were hidden, never the values."],
      },
      prompt:
        "Answer new messages in the support group. Open a ticket for every return or fault and send its number. If it’s about law or health, don’t answer; ask me.",
      uses: [
        ["I forgot my password.", "Writes out the steps from your help page."],
        ["What happened to D-1042?", "Finds the ticket and sends its status."],
        ["Nobody has answered in three days!", "Puts the message first and lets you know."],
      ],
      limits: [
        "Names and chat ids are never masked. The id of a contact’s chat contains the phone number.",
        "Masking works on text. It won’t hide a card number in a photo.",
        "It doesn’t replace a call centre. The default limit is 20 sends an hour per chat.",
      ],
    },
    shops: {
      slug: "small-business",
      name: "Small businesses",
      more: "Step by step for small businesses",
      tab: "Two trays of börek at ten tomorrow.",
      title: "Pigeonhole for small businesses: orders get written down while you work",
      description: "Bakery, boutique or hair salon: your agent reads WhatsApp orders, confirms them and prepares tomorrow’s list. Voice messages become text on your Mac.",
      h1: "Fill the order book while you serve customers.",
      lead: "Voice messages become text on your Mac. The agent confirms the order and prepares tomorrow’s list.",
      steps: [
        "Use the name of your shop.",
        "Add your regulars’ numbers and your orders group.",
        "Press Connect next to Claude Desktop, then quit it and open it again. No terminal needed.",
        "Pick the project, allow sending and approve.",
        "It reads the order, confirms it and adds it to the list.",
      ],
      setting: {
        title: "Turn voice messages into text",
        body: "You’ll find it on the Extensions page. It needs whisper-cpp and ffmpeg from Homebrew, plus a speech model.",
        shot: "transcribe",
        tips: ["The small model takes 488 MB.", "It’s a one-time setup. A friend who codes can do it for you."],
      },
      prompt:
        "Read the order messages. If the product, quantity and time are clear, confirm the order; if something is missing, ask. At seven in the evening, prepare tomorrow’s list.",
      uses: [
        ["Do you have the blue dress in 38?", "Boutique: checks the stock list and sets it aside."],
        ["Are you free on Saturday at two?", "Hair salon: checks the calendar and offers a time."],
        ["Are you open on Sunday?", "Sends your opening hours."],
      ],
      limits: [
        "When your Mac sleeps, so does Pigeonhole. Keep it awake while you expect orders.",
        "Read about the risk before you link your shop’s only number: WhatsApp may limit it.",
        "The agent answers while you keep its session open. Close it and it stops.",
      ],
    },
    agencies: {
      slug: "agencies",
      name: "Agencies and freelancers",
      more: "Step by step for agencies",
      tab: "Can we use the winter photo?",
      title: "Pigeonhole for agencies: keep every client in their own project",
      description: "One project, one agent and time-limited access per client. An agent sees only the WhatsApp chats of the client it is connected to.",
      h1: "Three clients? Open three pigeonholes.",
      lead: "Each client’s chats stay in their own project. An agent that asks about another client gets not permitted.",
      steps: [
        "Open a separate one for every client.",
        "Add that client’s group and contacts.",
        "Press Connect next to Cursor, then reload Cursor and sign in.",
        "Pick a single project, set access to 7 days and approve. Then it ends by itself.",
        "It works for its own client and can’t see the others.",
      ],
      setting: {
        title: "When the job ends, so does access",
        body: "From an hour to a year. When the time is up, Pigeonhole disconnects the agent.",
        shot: "projects",
        tips: ["Archive a project and agents can no longer see it.", "You can change an agent’s projects later."],
      },
      prompt:
        "Work through this client’s requests in order. When one is done, say so briefly in the group. If they ask about price or a delivery date, don’t answer; ask me.",
      uses: [
        ["Could the logo be a bit bigger?", "Changes the file and sends a preview link."],
        ["What did you do this month?", "Collects the work from the group and sums it up."],
        ["Can you resend the invoice?", "Finds the file and sends it to the chat."],
      ],
      limits: [
        "If you add the same person to two projects, both agents see that chat.",
        "Give one agent two projects and it reads both.",
        "If you have an NDA with a client, it should cover the agent’s AI provider as well.",
      ],
    },
  },

  missing: { title: "This pigeonhole is empty", body: "The page you are looking for doesn’t exist or has moved.", home: "Back to the home page" },
};
