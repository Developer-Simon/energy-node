---
title: "Automations: Single rules"
anchor_moves:
  what-is-learned: automations-learning.html#what-is-learned
  seasons-and-the-sun: automations-learning.html#seasons-and-the-sun
  outdoor-temperature-and-heating-season: automations-learning.html#outdoor-temperature-and-heating-season
  energy-learned-values: automations-learning.html#energy-learned-values
  shade-on-the-pv-curve: automations-learning.html#shade-on-the-pv-curve
  away-suggestion: automations-learning.html#away-suggestion
  where-a-switch-came-from: automations-learning.html#where-a-switch-came-from
  learning-phase: automations-learning.html#the-suggestions-band
  cards: automations-learning.html#the-suggestions-band
  what-you-can-do: automations-learning.html#the-suggestions-band
  rules-stay-yours: automations-learning.html#the-suggestions-band
---

# Automations: Single rules

## Single rules

The **Single rules** tab lists the rules. A collapsed row shows the rule's icon
tile, its name, the device path (the condition icons, an arrow and the action
icons), a status pill, the on/off switch and a chevron. A click on the row
expands it, and the icon tile collapses it again. The switch does not expand
the row.

The expanded card shows the live bars, the three columns **When all of these
apply**, **Then** and **Flow**, and the trigger strip. In the card head,
**Test** runs every action of the rule once, in order. **Edit** opens the
editor. A rule that is being edited shows neither button.

### Rule editor

![The rule editor](../images/dashboard-automation-rule-editor.png)

**Edit** opens the rule as sentence rows on desktop. Each condition and each
action is one row, with its field labels, and the **Flow** column holds the
cooldown, the run mode and **Record history**.

The footer has **Delete rule** on the left, and **Discard** and **Done** on the
right. **Discard** restores the rule as it was when you pressed **Edit**, so
nothing you changed in the editor stays. **Done** keeps the changes and leaves
the editor. Changes are not saved to the device until you save the document.

The rule editor has four parts.

- **When all of these apply** lists the conditions. All of them must hold
  for the rule to trigger. **Above** and **below** carry an up and a down arrow.
  A balance condition shows its **Hysteresis** directly in the card, a new one
  starts with 5 in the unit of its field (5 W for power).
  A time window and a sun window also take **days of the month**, 1 to 31, next to
  the weekdays. Without a chosen day the window applies every day. Like the
  weekdays, the day on which the window starts counts. A condition on an entity
  or a topic has the comparison **no new values**. It is met when the last
  message is older than the minutes you set. If no message has arrived since the
  service started, the time counts from the start of the service.
- **Then** lists the actions that run on a trigger.
- **Flow** sets the **Cooldown after triggering (s)**, the time a rule
  waits after a trigger before it may trigger again, the **Run mode** and
  **Record history**.
- **Repeat** is the **Repeat** segment of the run mode. It shows
  **Every (s) while met**, which makes the rule send its actions again while its
  conditions keep holding. **Once** sends them once per trigger. Repeat must be
  at least the minimum interval for commands (see [Settings](automations.md#settings)). The repeat is off
  for a rule with a toggle action, because every repeat would flip the state back.

### Action cards

Each action is a card with the icon of its kind. **Switch device** under
**+ Action** opens the device picker, a switch starts on On and a setpoint
with the device's current value. An action that sends to the command topic of
a known device shows as **Switch** or **Setpoint** with that device, **MQTT
command** is left for topics without a device. The **Advanced** tiles appear
once **+ Action** is open. **Switch** sets a device to
On, Off or Toggle. **Setpoint** sends a value to an output, and the value can
come from a measurement. **Notify** raises a notification with a level, a title
and a text. **MQTT command** publishes a payload to a topic. The head of a
setpoint card takes the colour of its device's role.

### Reading a rule

The state between conditions and actions shows the rule's current result, for
example **Waiting for hold time**, **Cooldown running** or **Energy balance
stale**. While a hold time or cooldown runs, the remaining time is shown below
it, together with the last trigger and how often the rule has fired.
[How it works](../services/automations-how-it-works.md#1-the-result-of-a-rule)
lists every result. When the service is offline, the state always reads
**Service offline**, because none of the values can be trusted.

Each condition shows one of three states, in a badge next to its line:

| State | Meaning |
|---|---|
| open | The condition is not met. The text beside the badge says why, for example that the threshold is not reached or that there is no value yet. |
| waiting | The condition is met and waits for its hold time. |
| met | The condition is met and its hold time is over. |

The expanded rule card also shows a trigger strip with the last four triggers.
Its time window fits those four triggers and is at least 30 minutes wide. The
strip needs **Record history** to be on for the rule. Otherwise the card says
that history is off for this rule. Above the blocks, each numeric condition has
a live bar with the caption **Now · field**. The value is on the left, the
threshold on the right, and a hatched part marks the hysteresis.

The live values come from the automation service, which evaluates every
`tick_interval_s` (default 10 s). They show what the rule last computed with,
not the newest value the dashboard has elsewhere. The header says how long ago
the service last reported. When it is offline, the page shows the last known
state.

With **Show history** on in the toolbar, each rule with a balance condition shows a
30 minute sparkline under its row. The line is the value of the balance field,
and the dashed line is the threshold. Grid export is shown as positive feed-in.
A rule without readings shows **No readings**. **Show full history** in the
expanded card opens the list of the last triggers of one rule, each marked as
Triggered, Blocked or Error. A trigger from a test carries a Test badge.

### On a phone

Below 900 px wide the toolbar has two rows. The first row switches between
**Scenarios** and **Single rules**. The second row has **Assistant**, **Save**
and a history icon button in place of the **Show history** switch. The button
is pressed while history is on.

A rule row shows its device path and a short status instead of the pill. The
short status is **met**, **not met**, **Cooldown**, **waiting**, **Error** or
**off**. The rule's switch stays at the right. When history is on, the sparkline
sits under the row.

The expanded card ends with a row of **Edit**, **Test** and a trash icon for
**Delete rule**. The editor head stays at the top while you scroll. It shows
the back tile, the name, the switch and one line with the status and the last
trigger. The footer with **Discard** and **Done** stays at the bottom. The
condition cards show their state badge, and the device and value fields take
the full width of the card.

## Testing an action

**Test now** on an action runs exactly that action at once, without checking
conditions, hold time or cooldown. For a publish action the dashboard first
shows the topic and payload that would be sent and asks for confirmation. The
result appears as a message: published, blocked with the reason, or failed.

- The test always uses the saved rule. With unsaved changes, save first.
- A test works on a disabled rule too.
- A test does not start the cooldown and does not count as a trigger.
- `publish_allowed_prefixes` applies to tests just as to real triggers.
- The button needs the `automations` role and a reachable service.

## Rules that refer to entities

When you pick an entity, the editor copies its topic (and for conditions its
value template) into the rule. The service works with that copy and never looks
at the device registry. If the entity changes later, for example because a
device was discovered again with a new topic, the editor shows a note with the
current topic. Conditions offer **Apply** to take it over. Nothing is updated
automatically, so a rule never points at a different device without you
noticing. If the entity is no longer in the registry at all, the rule keeps
running with the saved topic.

## Learned values

Some fields of a rule can take a learned value instead of a fixed number or
time. The node learns the value from your devices and your house, and the rule
uses it as soon as it is known. A rule still never changes by itself. The rule
keeps the learned value only because you chose it in the editor.

### Which fields take a learned value

Each of these fields has a switch between **Fixed value** and **Learned value**:

- the threshold of a balance condition,
- the value of a topic or entity condition, with **above** or **below** only,
- the start and the end of a time window,
- the hold time of every condition except the chain conditions.

### Bounds, fallback and shift

![A time window that follows a learned switch off time, with its bounds, fallback, shift and origin line](../images/dashboard-automation-learned-value.png)

A learned value always needs three settings:

- **At least** and **At most** for numbers, or **Earliest** and **Latest** for
  times. The learned value is kept between these bounds.
- **Without a learned value** is the fallback. It applies when nothing has been
  learned yet, when the stored value cannot be read, or when it is older than 7
  days. The fallback must lie between the bounds, and the minimum must not be
  above the maximum. The editor says so if it is not.
- **Shift** is optional. It is added after the value has been kept within the
  bounds, in the unit of the field, so minutes for times. A shift lets a time
  window keep its length, because its end moves with its start.

The age limit is `max_age_s` in the rule file. It defaults to 604800 seconds,
which is 7 days. Older values count as missing, and the fallback applies.

### The house is quiet

The condition type **House state** is met when the learned house state equals
**House is quiet** or **House is active**. Without a fresh value, the choice
**Without a fresh value** applies. The template **Off when the house is quiet**
switches a device off in that case. It sets its age limit to 2 hours (7200
seconds) instead of 7 days.

### What the rule card shows

A condition that takes a learned value shows three things:

- a chip with the name of the learned value and its current value,
- a range scale with the bounds and the current value,
- an origin line that says where the value comes from. It reads **Learned from
  N days** or **Learned from N runs**, with the time since the last change. When
  the value was clamped, it reads **Set to the bound, the learned value is ...**.
  When the fallback applies, it reads **Fallback value, because nothing has been
  learned yet or the value is too old**.

### Year course of a learned value

The rule card draws the course of a learned value over the year as a small line
under its scale. A sentence names the month with the highest value and the month
with the lowest. The line appears from 8 weeks of data on.

### Learned value condition

The condition type **Learned value** compares a learned number with a
threshold. Use it for numbers such as the PV reserve. The condition is met
when the learned number is **above** or **below** the threshold. The threshold
is a fixed number, or a reference to another learned value with its bounds.
You choose the type in the rule editor, and in scenarios too.

| Field | Meaning |
|---|---|
| `learned` | The learned number, for example `site/pv_reserve_w` |
| `comparison` | `above` or `below` |
| `threshold` | A fixed number, or a learned reference |
| `hysteresis` | Gap around the threshold, so the condition does not flicker |
| `fallback` | The number compared when the learned value is missing or older than `max_age_s` |
| `max_age_s` | Age limit in seconds, 604800 (7 days) by default |
| `hold_seconds` | Time the condition must stay met before it counts |

The hysteresis works as for balance conditions. With **above** the condition
turns on at the threshold and turns off at the threshold minus the hysteresis.

## Suggestions

The band above the list shows suggestions from how your devices are used. How
it works, what the tags mean and what each button does is described in
[The suggestions band](automations-learning.md#the-suggestions-band).

## Rule check

The rule check reads all rules and reports findings where a rule cannot work as
you probably intend. It runs on the dashboard and never changes a rule by
itself. Only you change a rule, in the editor, and it takes effect when you
save the document as usual.

### What is checked

The check reports eleven kinds of findings. Each one names the rules involved.

| Finding | What it means | Based on |
|---|---|---|
| Competes with a regulator | The rule publishes to the topic of an enabled scenario regulator, so the device gets two commands in turn. | Rules and scenarios |
| Contradicts another rule | Two rules send different commands to the same topic, and their conditions are the same or can apply at the same time. | Rules |
| Duplicate | Two rules do exactly the same. One of the two is enough. | Rules |
| Can never be met | The conditions rule each other out, for example above 500 W and below 300 W on the same value. | Rules |
| Device missing | The rule uses an entity that is no longer in the device registry. | Rules and registry |
| Triggers very often | The rule fired at least 12 times within one hour of the last 24 hours. | Observed triggers |
| Never triggers | An enabled rule known for 14 days did not fire in that time, and its value, seen on at least 7 days, never reached the threshold. | Observed triggers and values |
| Flapping | Two rules switch the same device back and forth faster than the device tolerates. | Rules and observed switching |
| No effect | A rule sends its command, but the device does not change in several cases. | Rules and observed switching |
| Often overridden | The device is switched back by hand or from outside soon after the rule switched it. | Rules and observed switching |
| Runs while offline | The start of the rule's time window falls into the usual offline time of the device. | Rules and observed switching |

A contradiction between rules with the same conditions is a fault. When the
rules only overlap, it is a warning, because they may never actually meet there.
The check compares thresholds on the same value and time windows with their
weekdays. All other conditions count as open. Rules with a learned value are not
compared.

**Never triggers** suggests the value that was reached on three of the last 14
days. Thresholds on the energy balance are rounded to 50 W, all other
thresholds to two significant digits.

A threshold that was reached in earlier months of the last year does not count
as a fault. Such a rule gets the note **Resting for the season** instead, which
is only information and has no fix.

The observed checks need data. A new installation has no history yet, so
**Triggers very often**, **Never triggers** and the reliability checks stay
silent until enough is recorded. The reliability checks need:

- **Flapping**: three changes between the two rules, over at least one day.
- **No effect**: three commands without effect.
- **Often overridden**: five switches set back within the time limit.
- **Runs while offline**: 14 days of data.

The check lists at most 20 findings, the most severe first.

### Fixes of the reliability findings

The four reliability findings follow the **Reliability** switch in the
[learning settings](settings.md#learning-features). With the switch off they do
not appear.

- **Flapping** offers **Set a minimum runtime**. It sets the hold time of the
  first condition of the rule that switches the device off. The hold time is the
  longer of the device's minimum runtime and three times the switching period.
  The minimum runtime is 10 minutes for a heat pump, 3 minutes for a wallbox,
  2 minutes for other switchable devices and none for lights.
- **No effect** reads the cause from the failed commands. When the device could
  not be reached at those times, or the failures bunch up at one time of day,
  only **Open rule** is offered. When the failures are spread over the day,
  **Merge as a repeat** sets a repeat every 60 seconds, so the command is sent
  again while the rule's conditions hold.
- **Often overridden** offers **Add a condition** when a time of day, a day
  type, the house load or the surplus separates the switches that were set back
  from the accepted ones. Otherwise it offers **Shift the time window**, which
  moves the start of the window to the usual time of the switch back.
- **Runs while offline** offers **Move before the outage**. It moves the start
  of the time window 5 minutes before the usual offline time of the device.

Each fix changes only the draft in the browser, as described above.

### Energy findings

These findings use the operating power of a device and the learned values of the
house. They are shown as soon as the data is there. None of them adds a load.

- **Feedback**: A rule switches on a load whose own power pushes the surplus
  below the switch-off threshold, so the rule turns itself off again. The
  finding shows the thresholds as a scale and offers **Widen the thresholds** for
  both rules in one step. It needs the learned operating power of the device and
  follows the **Reliability** switch. **Flapping** names feedback as the cause
  when the changes coincide with the power step of the load.
- **Competition**: Two or more rules start in the same quarter hour on the same
  surplus, and the grid supplies power afterwards. The finding shows a staircase
  of thresholds, one step per rule. A step that is rarely reached in the
  recent weeks is marked as resting. **Stagger the thresholds** applies the
  staircase to all rules at once.
- **Resting for the season until week n**: A PV threshold that the learned PV
  curve reaches again in a later calendar week shows that week. A threshold the
  plant never reaches stays **Never triggers**.
- **Base load rises**: The night load of the house stays higher than expected
  for several weeks. With an outdoor temperature sensor the expectation follows
  the temperature when the night load depends on it, so the start of the heating
  season is not reported. A real rise that comes together with falling
  temperatures can then stay hidden. The finding names a device that explains at least half of
  the rise and, for a switchable device, offers the template **Off at night**. Without a switchable device the finding appears as a notice on the [Monitoring](monitoring.md) page.
- **Battery full early**: The battery reaches 97 % before the sun is highest, on
  most of the last days. This is information only and appears as a notice on
  the [Monitoring](monitoring.md) page.
- **Battery empty before morning**: The battery is empty before sunrise, and it
  was not just as empty in the same weeks of the year before. The finding names
  the devices that use most of the missing night energy. It needs a record of
  the year before and stays silent until the node has collected it. With a switchable device it offers **Off at night**, without one it appears as a notice on the [Monitoring](monitoring.md) page.

The template **Off at night** switches a device off from the usual night rest to
the usual start of the day. Without learned values it uses 23:00 to 06:00.

### The mark and the popover

![The popover of a rule check finding with its fix](../images/dashboard-automation-finding-popover.png)

A rule with open findings shows a mark at its head, labelled **Show the finding
for this rule**. A click opens a popover with:

- the cause, as a title and a sentence, with the facts behind it,
- a before and after graphic that shows the recorded triggers or values next to
  the threshold, where the finding has such evidence,
- one or two prepared fixes as buttons, for example **Hysteresis 100 W**,
  **Cooldown 10 minutes**, **Threshold to 350** or **Turn this rule off**. A
  finding without a prepared fix offers **Open rule** only.

A fix changes only the draft in the browser. It opens the rule in the editor, and
the change reaches the device when you save the document, as with any other
edit. The system never saves a fix on its own.

### Ignoring a finding

**Ignore** hides a finding. The page then shows **Finding hidden** with an undo
button, which shows the finding again. Hidden findings stay hidden after a
reload. A finding of a rule that no longer exists is removed from the list of
hidden findings automatically. Ignoring needs the automations role.

### The dot on the Automations tab

While findings are open, the **Automations** tab shows a dot. The dot goes away
when no open finding is left, either because you fixed the rules or because you
ignored the findings.

### Where the data is stored

The check keeps its observations in `<dataDir>/autolearn/checks.json` and the
hidden findings in `<dataDir>/autolearn/ignored.json`. Both files belong to the
history part of a backup. The endpoints are described in the
[dashboard API](../developing/api-data.md).
