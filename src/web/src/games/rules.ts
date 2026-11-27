// Rules + a worked example for each game, shown behind the ⓘ button on the games
// index and in-game. English for now (the game UIs are English too); i18n TODO.
// Keys are the client slugs used in GamesPage / the routes.

export interface GameRules {
  icon: string;
  title: string;
  players: string;
  summary: string;
  steps: string[];
  example: string;
}

export const GAME_RULES: Record<string, GameRules> = {
  bomberman: {
    icon: "💣",
    title: "Bomberman",
    players: "2–4 players",
    summary: "Blow up crates and opponents — last one standing wins.",
    steps: [
      "Move with WASD / the arrow keys, or the on-screen pad on mobile.",
      "Drop a bomb with Space (or the 💣 button); it explodes in a + shape a moment later.",
      "Blast crates to reveal power-ups: more bombs, a bigger blast, extra speed.",
      "Never stand in your own blast. The last player alive wins the round.",
    ],
    example: "Drop a bomb beside a crate, then duck around a corner before it goes off.",
  },
  codenames: {
    icon: "🕵️",
    title: "Codenames",
    players: "4+ players in two teams, or 2 players co-op (Duo)",
    summary: "Spymasters give one-word clues; their team finds its agents without hitting the assassin. Duo mode: two players find 15 agents together.",
    steps: [
      "Two teams. One player per team is the Spymaster and alone sees the secret colour key.",
      "On your team's turn the Spymaster says one word + a number — how many cards the word points to.",
      "Teammates tap cards. Your colour → keep guessing; a bystander or the enemy's card → your turn ends.",
      "Tap the single assassin and your team loses instantly. First team to find all its agents wins.",
      "Duo (host picks it in the lobby): each of you sees your own side of the key (9 agents, 3 assassins). Take turns: one clues, the other taps.",
      "Duo: an agent lets you keep tapping, a bystander ends the turn, any assassin loses. Find all 15 agents within 9 turns, then it is sudden death: no clues, any miss loses.",
    ],
    example: "Your agents include APPLE, BANANA and GRAPE → clue: “Fruit, 3”.",
  },
  themind: {
    icon: "🧠",
    title: "The Mind",
    players: "2–4 players, co-op",
    summary: "Play your cards onto one pile in rising order — with no talking.",
    steps: [
      "Everyone holds number cards from 1–100 (one each at level 1, two at level 2, and so on).",
      "At any moment, anyone may play their lowest card onto the shared pile.",
      "No talking about numbers — read the timing together.",
      "Play while someone still holds a lower card and you lose a life. Clear every level to win.",
    ],
    example: "You hold 48. If it feels like no one has anything lower, play it — but if someone held 12, that's a life lost.",
  },
  thegame: {
    icon: "🃏",
    title: "The Game",
    players: "1–5 players, co-op",
    summary: "Empty the whole deck onto four piles — two count up, two count down.",
    steps: [
      "Two piles start at 1 and must go UP; two start at 100 and must go DOWN.",
      "On your turn play at least 2 cards (just 1 once the draw pile is empty).",
      "Up-piles take a higher card; down-piles take a lower one.",
      "The trick: you may also jump exactly 10 the “wrong” way (e.g. an up-pile on 55 accepts 45).",
      "Play every card to win. If a player can't make their minimum, everyone loses.",
    ],
    example: "An up-pile shows 50 → play 51 or 73… or exactly 40 (ten back).",
  },
  wavelength: {
    icon: "📡",
    title: "Wavelength",
    players: "4+ players, two teams",
    summary: "A psychic hints at a hidden spot on a spectrum; their team dials to it.",
    steps: [
      "Two teams. Each round one player on the active team is the Psychic and secretly sees a target zone on a dial between two opposite ideas.",
      "The Psychic gives a one-line clue pointing at the target.",
      "Their team moves the dial to guess — a bullseye is 4 points, then 3, then 2 as you drift further.",
      "The other team then bets whether the real target is left or right of that guess (+1 if right).",
      "First team to 10 points wins.",
    ],
    example: "Spectrum “Cold ↔ Hot”, target near the hot end → clue: “a fresh espresso”.",
  },
  justone: {
    icon: "💡",
    title: "Just One",
    players: "3–8 players, co-op",
    summary: "Help one player guess a mystery word — but matching clues cancel each other out.",
    steps: [
      "Each round one player is the guesser and does not see the mystery word; everyone else does.",
      "Every other player secretly writes a single-word clue for it.",
      "Clues are revealed together — any that are identical (or equal to the word) are struck out.",
      "The guesser reads the surviving clues and makes one guess. Score a point for the whole team if it's right.",
    ],
    example: "Word “Beaver”. Clues “dam”, “wood”, “teeth” → the guesser sees all three. But if two people both wrote “dam”, both vanish.",
  },
  loveletter: {
    icon: "💌",
    title: "Love Letter",
    players: "2–4 players",
    summary: "Hold one secret card, use its power to knock out rivals, and be the last one standing.",
    steps: [
      "You always hold one secret card (values 1–8). On your turn draw a second and play one of the two.",
      "Each card does something: the Guard (1) guesses a rival's card to knock them out, the Baron (3) compares hands, the Prince (5) forces a discard, the Princess (8) loses if you ever discard it.",
      "The Handmaid (4) protects you for a turn; the Countess (7) must be played if you also hold a King or Prince.",
      "Last player left — or the highest card when the deck runs out — wins the round and a token. First to the token goal wins.",
    ],
    example: "You play a Guard and guess “Priest” on Sam. If Sam holds the Priest, they're out of the round.",
  },
  decrypto: {
    icon: "🔐",
    title: "Decrypto",
    players: "4+ players, two teams",
    summary: "Clue your own team toward a secret code while the enemy tries to crack it from your clues.",
    steps: [
      "Two teams, each sharing four secret words in slots 1–4 (only your team sees them).",
      "Each round one teammate sees a 3-digit code (e.g. 4-2-1) and gives one clue per digit, hinting at the word in that slot.",
      "Your team must decode its own code; the other team tries to intercept it from the clues (and all past clues).",
      "Intercept the enemy twice to win. Miss your own code twice and you lose.",
    ],
    example: "Your words are 1 Apple, 2 River, 3 Clock, 4 Tiger. Code 3-1-4 → clues “tick”, “core”, “stripes”.",
  },
  hanabi: {
    icon: "🎆",
    title: "Hanabi",
    players: "2–5 players, co-op",
    summary: "Build five firework stacks 1→5 — but you can see everyone's cards except your own.",
    steps: [
      "You hold your cards facing OUT: everyone sees them but you. You only know what others have hinted.",
      "On your turn do one thing: give a hint (spend a token, point out all of one colour or one number in a teammate's hand), discard a card (regain a token), or play a card.",
      "A played card must be the next number for its colour (stacks go 1→5). A wrong play burns one of three fuses.",
      "Lose all three fuses and the show ends. Finish all five stacks for a perfect 25.",
    ],
    example: "A teammate's hand shows a red 1 (you can see it, they can't). Hint “red”, or hint “1”, to point it out.",
  },
  crawler: {
    icon: "🏰",
    title: "Totem Crawler",
    players: "1–6 players, co-op",
    summary: "Roll dice, explore a dungeon of tiles, and beat the boss before the tile stack runs out.",
    steps: [
      "On your turn, roll your dice. Each die can be spent on an action your sheet allows: Move, Attack, a Special, or Courage. Higher dice can also do lower actions, so no roll is wasted.",
      "Move one square per Move die. Leaving a tile lets you lay the next tile and pick how it is oriented.",
      "Fight a monster on your tile by spending Attack dice: each die that meets its Armour is a hit; enough hits kill it, otherwise it hits back for its Damage (minus your Shields). Combat settles at end of turn.",
      "Spend Courage (earned on high dice and on kills) to reroll a die or unlock your two specials. The boss is shuffled into the last tiles: beat it to win, but a drained stack or a wiped party loses.",
    ],
    example: "You roll 1, 2, 5, 6. Spend the 5 to Attack a Gor (Armour 4) for a hit, the 6 as Courage, the 2 to Brace an ally for Shields, and the 1 to Move toward the exit.",
  },
  skyjo: {
    icon: "🂡",
    title: "Skyjo",
    players: "2–8 players",
    summary: "Lower your 3×4 grid's total. Lowest total when someone passes 100 wins.",
    steps: [
      "Everyone starts with 12 face-down cards and flips 2 of them.",
      "On your turn, either draw the top of the deck (then keep it in place of a grid card, or discard it and flip one face-down card) or take the top discard (and swap it into your grid).",
      "Three face-up cards of the same value in a column clear (they score 0), so matching columns is the way to cut your total.",
      "When one player turns their whole grid face-up, everyone else takes one more turn, then all grids are revealed and scored (sum of your cards; cards run -2 to 12).",
      "The round-ender's score is doubled if they did not finish lowest. First past 100 points ends the game; the lowest total wins.",
    ],
    example: "You draw a -2 from the deck and swap it over a face-down card: your total drops and the replaced card goes to the discard, face-up, for the next player.",
  },
  hopper: {
    icon: "🐸",
    title: "Hopper",
    players: "1–8 players, race",
    summary: "A realtime road-and-river crossing: hop your frog to the home slots before the traffic or the water gets you.",
    steps: [
      "Everyone races across the same levels at the same time, each on their own board.",
      "Hop with the arrow keys or WASD: cross the road dodging traffic, then the river by riding logs (don't fall in).",
      "Fill every home slot at the top to clear the level and move to the next, harder one.",
      "A hit, a dunk, or running out of time costs a life; lose them all and you're out.",
      "Score from forward progress, filled slots and time bonuses. Highest score when everyone's done wins.",
    ],
    example: "On the river, land on a drifting log and it carries you sideways — ride it, then hop off before it leaves the screen.",
  },
  shithead: {
    icon: "🃏",
    title: "Shithead",
    players: "2+ players",
    summary: "Shed all your cards before everyone else; the last one still holding cards is the shithead.",
    steps: [
      "Everyone has three face-down cards, three face-up on top of them, and a hand (bigger with fewer players: 5 each for 2, 4 for 3, 3 for 4+).",
      "On your turn play a card equal or higher than the pile top (drawing back up to your hand size while the deck lasts); magic cards change that.",
      "Magic: 2 resets · 7 makes the next player go equal-or-lower · 8 reverses direction · 10 burns the pile (and you go again) · a Jack copies the card under it.",
      "Four of a kind in a row burns the pile; four 10s in one move wins the whole game instantly.",
      "Can't (or won't) play? Pick up the whole pile. When your hand and face-ups are gone, play your face-down cards blind.",
    ],
    example: "A 7 is played on a 5 — the next player must play a 5 or lower (or a magic card), or pick up the pile.",
  },
  durak: {
    icon: "🂡",
    title: "Perevodnoy",
    players: "2+ players",
    summary: "Durak with transfers (perevodnoy): attack and defend with a trump suit, and pass the attack on instead of defending. Don't be the last one holding cards (the durak).",
    steps: [
      "Everyone gets six cards; one suit is trump (shown by the turned bottom card) and beats any other suit.",
      "The attacker plays a card; you (and the other attackers) may throw in more cards, but only of ranks already on the table.",
      "The defender beats each card with a higher card of the same suit or any trump. Beat them all and the cards are discarded; fail and you take the whole pile.",
      "Before beating anything you can instead transfer: add a card of the same rank to pass the attack to the next player.",
      "Draw back up to six after each round while the deck lasts. Once it's empty, empty your hand to get out — the last player left holding cards is the durak.",
    ],
    example: "Trump is ♣. An attacker leads the 9♦; you beat it with the 10♦, or with any club. Can't or won't? Take the pile.",
  },
  "durak-classic": {
    icon: "🂡",
    title: "Durak",
    players: "2+ players",
    summary: "Plain throw-in Durak (podkidnoy): attack and defend with a trump suit, no transfers. Don't be the last one holding cards (the durak).",
    steps: [
      "Everyone gets six cards; one suit is trump (shown by the turned bottom card) and beats any other suit.",
      "The attacker plays a card; you (and the other attackers) may throw in more cards, but only of ranks already on the table.",
      "The defender beats each card with a higher card of the same suit or any trump. Beat them all and the cards are discarded; fail and you take the whole pile.",
      "There is no transfer in this variant: you either beat every attack or take the pile.",
      "Draw back up to six after each round while the deck lasts. Once it's empty, empty your hand to get out — the last player left holding cards is the durak.",
    ],
    example: "Trump is ♣. An attacker leads the 9♦; you beat it with the 10♦, or with any club. Can't or won't? Take the pile.",
  },
  questions: {
    icon: "💬",
    title: "Questions",
    players: "2+ players, co-op",
    summary: "A conversation deck: draw a prompt, talk it over, draw the next. No winner, no timer.",
    steps: [
      "The host starts; a question is drawn and shown to everyone in the room.",
      "Talk it over together, as deeply or as lightly as you like.",
      "Anyone can draw the next question, and filter the draw by category (icebreaker, deep, relationship, and so on).",
      "Give a question a 👍 or 👎 to tell us which prompts land well, or suggest your own for review.",
    ],
    example: "Category “Know yourself” draws: “What's the kindest thing a stranger has ever done for you?” — then the table takes turns answering.",
  },
};
