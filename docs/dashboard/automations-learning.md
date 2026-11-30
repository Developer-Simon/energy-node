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

![The suggestions band with an open suggestion](../images/dashboard-automation-suggestions.png)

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

A rule with open findings shows a mark in its header. The popover, the fixes and **Ignore** are described in [The mark and the popover](automations-rules.md#the-mark-and-the-popover).

## Kinds of suggestions and findings

The tables give the minimum data each kind needs before it can appear.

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
| Never triggers | A rule known for 14 days has not fired in that time, and its threshold lies outside every value measured on at least 7 days | 14 days, values on 7 days |
| Triggers very often | A rule fires at least 12 times within one hour of the last 24 hours | 12 triggers in one hour |
| Contradicts, duplicate, can never be met, device missing | Problems that the rule text alone shows | None, shown at once |

## What the node learns

### What is learned

- the usual switch on time, the usual switch off time and the usual runtime of
  each device,
- the start of the day and the night rest of the house, without the power of
  devices that a rule switched on,
- the house state, **House is active** or **House is quiet**, from the
  consumption of the last hours,
- the typical operating power and the typical cycle energy of a device, once
  it has run at least 8 cycles,
- the PV reserve and the surplus left today, from the solar system.

The learned values follow the **Learn patterns** switch and the **Habits**
switch in the [learning settings](settings.md#learning-features). With
**Learn patterns** off, the values stay at their last state, and rules that use
them fall back to their fallback after 7 days.

### Seasons and the sun

The node keeps a season memory. It holds weekly figures per calendar week for
three years, in the data directory and in the backup. When the memory is empty,
for example after an update to this version, the node fills the past weeks once
from the energy statistics. A week with fewer than four days of data does not
count.

The sun needs a location in the automation settings. Without one, the node
learns neither the best PV curve nor the PV reserve, the remaining surplus or
shade. While **Learn patterns** is on, it shows the hint **Location missing** on
the [learning features](settings.md#automations) page, and for a plant with a PV
role also on the [Monitoring](monitoring.md) page. The sun times are then not
used, and every switching time stays a clock time.

**Switch times** can follow the clock or the sun. A habit that follows sunset
or sunrise is suggested as a sun habit. Its time window starts at the event plus
the offset and lasts 5 minutes. When the sun times barely moved over the learning
period, around the solstices for example, the two cannot be told apart, and the
clock applies. The season check runs again later and then decides. Clock habits
use local time, so the change to summer time does not move them.

**Overridden** shows two sun features, the sun elevation and the minutes to
sunset, when they explain why a rule was overridden. The suggested fix adds a
sun time condition to the rule.

### Outdoor temperature and heating season

Set the outdoor temperature on the [learning features](settings.md#automations)
page. Only temperature sensors can be chosen. The node writes the average of
each 15 minutes into the daily profiles. Days without a value are left out of
the temperature model.

When the energy use of a device rises as the outdoor temperature falls, the node
finds the temperature below which the rise starts. This is the knee. If the
knee is found, the season **Heating season, below X °C** applies to the findings
that depend on it. Such a finding rests while the average outdoor temperature of
the last 3 days stays above the knee.

The suggestion **only below X °C** adds an outdoor temperature condition to a
rule. It only runs when the outdoor temperature is below the knee. The
suggestion appears when the device uses clearly more energy in cold weeks than
in warm ones.

### Energy learned values

The node also learns from the energy side of your house. These values are
numbers with a unit, and they can be used wherever a number takes a learned
value.

- **Typical operating power** of a device, in W. The node watches when a device
  runs a cycle, for example a washing machine. A cycle starts when the power
  stays above a limit for two minutes and ends after a pause. The value is the
  usual power while the device works, rounded to 10 W.
- **Typical cycle energy** of a device, in Wh, rounded to 10 Wh. A device with
  several programs gets the value of the program it runs most often. The other
  programs are listed in the origin line of the value.
- **PV reserve**, in W. It is the power the solar system could deliver right now
  and does not, for example because a regulator holds it back. The node learns
  what the system can deliver on a clear sky from the few moments when it ran
  unthrottled, and scales that with the weather of the day. A load that switches
  on and is covered by the solar power counts as a measurement too. Without a
  recent measurement the weather factor returns to a usual value. Once 60
  measured minutes exist within 28 days, that is their median. The value prefers
  to promise too little. Without an unthrottled moment for two hours it is halved
  and marked **Estimate**.
- **Surplus left today**, in Wh. It is the solar energy that the house will not
  use for the rest of the day. The node looks for the days that behaved like
  today so far and reports an amount that was reached on three of four of them.
  A nightly check compares the forecast with what happened. When the forecast is
  not better than a plain seasonal median over 14 days, the median is published
  and marked **Estimate**.

A value marked **Estimate** is a guess, not a measurement. The rule editor shows
the mark next to the current value.

The assistants use the typical operating power too. When you choose a device in
the template for surplus switching or surplus charging, the switch on threshold
starts at the operating power plus 100 W, rounded up to 100 W.

### Shade on the PV curve

If the solar system is shaded by a tree or a building at the same place in the
sky on many clear days, the node reports **A fixed shadow is pulling down PV
power**. The note names the time of day, the weeks of the year and a rough
yearly loss in kWh, and it draws the day curve with the best possible curve
dashed. It is only information and has no fix. In the shaded part of the sky the
best possible curve follows the measured power, so the PV reserve and the
surplus values leave the shade out. When the shade disappears, the next check
removes it again.

The learned PV model needs the location of the house, see the [learning features](settings.md#learning-features).

### Away suggestion

The suggestions band can suggest switching off a device while the house is
away. It only suggests switchable devices whose mean energy on the absence days
is above 0.2 kWh and below half of their mean on the other days. Devices that
run all the time, such as fridges, are left out, because switching them off
would do harm.

## Learned values in conditions

A condition can use a learned value instead of a fixed number or time. The fields, bounds, fallback and the display on the rule card are described in [Learned values](automations-rules.md#learned-values).

## Results check and season drift

Once you adopt a suggestion, the node measures what it changed.

### Results check

![Timeline of the results check: up to four weeks of baseline, the partial week of the change, then eight weeks of measured effect](../images/results-check-timeline.svg){: .sketch}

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

### Where a switch came from

The learning features record where each switching command comes from. The
dashboard tells a rule from a hand switch and from an outside change. A command
sent through the dashboard is a hand switch, and everything else counts as
outside. The daily profiles hold these origins in 15 minute steps and are kept
for 56 days by default, see [Recording](settings.md#recording). Nothing changes
a rule by itself. Learned patterns only appear as suggestions.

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

The reset needs the permission `edit_setup`.

## Performance levels

Learning costs computing time and memory. The learning level decides how much
the node does and how many minute values it keeps in memory. The levels are
**Automatic**, **Economical**, **Balanced** and **Full**. The
minute values kept in memory cover 3 days at the economical level, 7 days at
the balanced level and 14 days at the full level. The
[performance page](settings-performance.md) describes the levels.

The [Monitoring](monitoring.md) page shows the same learned values again, under
**Learned values**.
