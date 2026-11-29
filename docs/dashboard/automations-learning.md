---
title: "Automations: Learning"
---

# Automations: Learning

The node watches how you use your devices and how your rules behave. From that
it makes suggestions for rules, measures what an adopted suggestion changed,
and keeps learned values that rules can use. This page gives the overview. The
details of single rules are in [Single rules](automations-rules.md), the
settings are in [Learning features](settings.md#learning-features).

## What the node never does

The node never changes a rule by itself. A suggestion opens the assistant or the
editor, and the change only reaches a rule when you save it. Learned values are
only used by a rule that you have set up to use them.

Learned values are published on MQTT as retained messages, so other systems can
read them. The rule check always runs. It only reads the trigger history and writes
nothing new.

## The suggestions band

The band sits above the list on the **Automations** page.

- It shows up to three suggestions side by side. **+N** counts the rest, up to
  20 in total. Use **Less** to fold the list back.
- Tap a suggestion to open it under the band. The open card shows the full
  evidence, the facts behind it and the buttons.
- The small label above the title names the group: **Habit**, **Energy**,
  **Reliability**, **Rule check** or **Effect**.
- The tag **Sure** means the pattern is clear. **Estimate** means it is likely,
  but the data is still thin, or it uses a borrowed value, such as last year.
- A pill shows the season the suggestion applies to: **Applies all year**, the
  weeks from and to, or **Heating below** a temperature.
- **Open in assistant** opens the assistant with a matching template filled in.
- **Later** hides the suggestion for seven days.
- **Do not suggest again** hides it for good. It does not ask first.
- After **Later** or **Do not suggest again**, the band shows **Suggestion
  hidden** with **Undo** for six seconds.
- A suggestion you adopted does not come back while its rule exists.

Until the first pattern is reliable on at least 10 days, the band reads
**Learning for N days from M devices** and shows no suggestions. When
**Learn patterns** is off, the band is hidden.

## Marks on rules

A rule with open findings shows a mark in its header. The colour of the mark
shows how serious the finding is, from a note to a warning to an error.

- A click opens a popover with the cause, a before and after graphic and the
  prepared fixes, for example **Hysteresis 100 W** or **Threshold to 350**.
  A fix changes only the draft in the browser.
- **Ignore** hides the finding for this rule. The page shows **Finding hidden**
  with **Undo**. Ignored findings stay hidden after a reload.

## Kinds of suggestions and findings

The tables give the minimum data each kind needs before it can appear. The
numbers are the limits in the code, so they may differ slightly from the
description in the design notes.

### Habits

| Kind | What it says | Minimum data |
|---|---|---|
| Switch time | You switch a device by hand at about the same time | 10 days |
| Run time | A device stays on much longer than usual | 10 runs, two of them far too long |
| Follows | A device is almost always switched shortly after another one | 10 cases |
| Away standby | A device keeps drawing power while nobody is home | 2 days with nobody home |

### Energy

| Kind | What it says | Minimum data |
|---|---|---|
| Base load | The house needs noticeably more or less power at night | 35 nights, or 14 nights with earlier years known |
| Battery | The battery is full too early or empty at night | 10 days |
| Surplus window | The surplus covers a device on most days in a fixed window | 10 days |
| Threshold | A start threshold is too high or too low | 14 days replayed |
| Outdoor temperature | A device only heats below a certain outdoor temperature | 21 days with an outdoor temperature |
| Run energy | Duration and energy of one run of a device | 8 runs |
| Load shift | A device runs from the grid although the day had enough surplus | 8 runs |
| Regulator | The regulator of a zero feed-in scenario does not fit the plant | 200 changes of the regulator |
| Shade | A fixed shadow pulls PV power down at the same spot in the sky | 5 clear days |

### Reliability

These kinds are switched by the **Reliability** switch.

| Kind | What it says | Minimum data |
|---|---|---|
| Flapping | Two rules keep switching a device back and forth | 3 changes over at least one day |
| No effect | A rule sends commands that change nothing | 3 failed actions |
| Offline window | A device is usually unreachable at the same time of day | 14 days |
| Overridden | You switch a device back by hand shortly after a rule did | 5 cases |
| Competition | Several rules switch on at the same surplus | 3 days with a competing quarter hour |
| Feedback | A rule switches a load that pulls the surplus below its own switch-off limit | 3 days of minute values |

### Rule check

These checks always run.

| Kind | What it says | Minimum data |
|---|---|---|
| Never triggers | A rule has not fired for 14 days, and its threshold lies outside what was measured | 14 days |
| Triggers very often | A rule fires more than 12 times within one hour | 12 triggers in one hour |
| Contradicts, duplicate, can never be met, device missing | Problems that the rule text alone shows | None, shown at once |

## Learned values in conditions

A condition can use a learned value instead of a fixed number or time. Such a
value has these parts:

- A switch named **Fixed or learned value**, set to **Fixed value** or
  **Learned value**.
- **At least** and **At most** for numbers, **Earliest** and **Latest** for
  times. The node keeps the value inside these bounds.
- **Without a learned value**, the fallback. It applies when nothing has been
  learned yet, or when the value is older than the maximum age.
- **Value counts for at most**, the maximum age. It is seven days by default.

The rule card shows the current value, its bounds and how the value moved over
the year, with the high and the low and the months they fell in.

## Results check and season drift

Once you adopt a suggestion, the node measures what it changed.

### Results check

- The first effect appears in the first full calendar week after the change.
  Until then the mark on the rule says **Effect visible from** and a date.
- The comparison uses up to four full weeks before the change as the baseline.
  At least two of them need data on five days.
- Each week is measured in one unit. Device energy is shown in kWh per week,
  manual actions in actions per week. For energy suggestions the measure is the
  grid share of the device energy.
- The expected value of each week comes from the same calendar week of the year
  before. Without these earlier figures, energy suggestions use the PV curve
  instead, and the other suggestions use no season correction. The effect is
  then marked **Estimate**. Manual actions have no season correction and are
  therefore always an estimate.
- The result shows the value before the change and the value since, and the
  number of times you overrode the rule by hand.
- Every rule and scenario that came from a suggestion shows an info mark with its
  result.
- After **Delete learned data** the mark of an adopted rule says **No comparison
  data**, because the days before the change are gone.
- When the range of the effect includes zero, the result says **Not measurable
  yet** instead of a number. This happens when the week varies more than the
  effect.
- [Monitoring](monitoring.md#notices) lists each measured result under **Results
  check** for eight weeks after the change, with its confidence. **Acknowledge**
  moves it to the acknowledged notices. A result is not a suggestion, so the
  suggestion band does not show it.

### Season drift

Each night the node checks whether the values of an adopted suggestion still
fit. Four things can drift: a switch time, a surplus window, the consumption
while away and a proposed threshold. The comparison uses one value per night,
over up to 28 nights. When the difference stays in one direction, the rule gets
a finding such as **Rule: the switching time has moved**, with the old and the
new value. A fix for a threshold changes the value in the rule. The other fixes
open the assistant, which replaces the rule, or the scenario for a surplus
window. Nothing is stored until you save.

## Recording, storage and privacy

### What is kept

- **Daily profiles** hold, per device, one value for each of the 96 quarter hours
  of a day, and the site values. They are the base of the habit and energy
  suggestions. They are kept for 56 days by default, and at least 14 days.
- **Minute values** are optional. They hold the power of every minute and the
  switch events with their origin. The node tells apart switches made by a rule,
  by hand in the dashboard, and from outside, such as a wall switch or a
  manufacturer app. The minute values are kept in memory, on an extra drive or on
  the system drive. The settings card explains the choice, see
  [Recording](settings.md#recording).
- **Home Assistant** can be the source of the minute values when the Companion is
  connected. After a restart, the node fetches the gaps from Home Assistant when
  it needs them. These fetched values are not stored.
- **Seasonal data** keeps weekly figures for the season, so that a season can be
  compared with the year before.

### What the backup contains

The backup includes the learning state, the daily profiles, the season memory,
the rule trigger counts, the hidden findings, the suggestion state and the
measured effects of adopted suggestions. It also
includes the PV model and forecast files, the cycle data, the chain data and the
automation history. The minute values are not part of the backup. The node
learns them again.

### Deleting the learned data

**Delete learned data** on the settings page asks for confirmation first. It
deletes the learned values, which are also cleared on MQTT, the daily profiles,
the minute values, the PV model and weather data, the forecast, the cycle data,
the reaction times, the chain data and the measured effects of adopted
suggestions. The node starts learning again afterwards.

The following stay:

- the season memory, so a season is still known after the reset,
- the rule trigger counts that the rule check uses,
- dismissed suggestions and **Later** postponements,
- hidden findings from **Ignore**,
- your settings, including the learning switches.

The reset needs the right to reset the learning features.

## Performance levels

Learning costs computing time and memory. The learning level decides how much
the node does and how many minute values it keeps in memory. The levels are
**Automatic**, **Balanced**, **Economical** and **Full**. The
minute values kept in memory cover 3 days at the economical level, 7 days at
the balanced level and 14 days at the full level. The
[performance page](../operating/performance.md) describes the levels.

The [Monitoring](monitoring.md) page shows the same learned values again, under
**Learned values**.
