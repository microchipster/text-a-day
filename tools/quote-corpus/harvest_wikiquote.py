import json, os, re, sys, time, urllib.parse, urllib.request, concurrent.futures
sys.path.insert(0, os.path.dirname(__file__))
from common import clean_wiki

OUT = "raw/wikiquote"
os.makedirs(OUT, exist_ok=True)

TOPICS = ""
AUTHORS = ""
extra = ["William Shakespeare","Oscar Wilde","Mark Twain","Samuel Johnson","Winston Churchill","Abraham Lincoln","Benjamin Franklin","Aristotle","Plato","Socrates","Cicero","Seneca","Marcus Aurelius","Epictetus","Friedrich Nietzsche","Arthur Schopenhauer","Immanuel Kant","Georg Hegel","Karl Marx","Friedrich Engels","Voltaire","Jean-Jacques Rousseau","Michel de Montaigne","Blaise Pascal","René Descartes","Baruch Spinoza","Goethe","Schiller","Kafka","Rilke","Thomas Mann","Hermann Hesse","Bertolt Brecht","Heinrich Heine","Dostoevsky","Tolstoy","Chekhov","Gogol","Pushkin","Turgenev","Nabokov","Solzhenitsyn","Victor Hugo","Balzac","Stendhal","Flaubert","Proust","Camus","Sartre","Baudelaire","Rimbaud","Verlaine","Charles Dickens","Jane Austen","George Eliot","Virginia Woolf","James Joyce","Samuel Beckett","Jonathan Swift","Joseph Conrad","D. H. Lawrence","Aldous Huxley","George Orwell","Evelyn Waugh","P. G. Wodehouse","Edgar Allan Poe","Walt Whitman","Emily Dickinson","Robert Frost","T. S. Eliot","Ezra Pound","William Blake","William Butler Yeats","John Keats","Percy Bysshe Shelley","Lord Byron","Alfred Tennyson","Robert Browning","John Milton","Geoffrey Chaucer","Ben Jonson","John Donne","Alexander Pope","Herman Melville","Nathaniel Hawthorne","Henry David Thoreau","Ralph Waldo Emerson","F. Scott Fitzgerald","Ernest Hemingway","William Faulkner","John Steinbeck","Kurt Vonnegut","Ray Bradbury","Philip K. Dick","Ursula K. Le Guin","Isaac Asimov","Arthur C. Clarke","Robert Heinlein","Douglas Adams","Terry Pratchett","Neil Gaiman","George R. R. Martin","J. R. R. Tolkien","C. S. Lewis","H. P. Lovecraft","Agatha Christie","Dorothy L. Sayers","Raymond Chandler","Dashiell Hammett","Jorge Luis Borges","Gabriel García Márquez","Pablo Neruda","Julio Cortázar","Octavio Paz","Fyodor Dostoevsky","Ivan Turgenev","Anton Chekhov","Nikolai Gogol","Mikhail Bulgakov","Miguel de Cervantes","Federico García Lorca","Confucius","Laozi","Sun Tzu","Zhuangzi","Mencius","Buddha","Nagarjuna","Rumi","Hafez","Omar Khayyam","Muhammad Ali","Malcolm X","Martin Luther King Jr.","Frederick Douglass","Booker T. Washington","W. E. B. Du Bois","Langston Hughes","Maya Angelou","James Baldwin","Toni Morrison","Zora Neale Hurston","Ralph Ellison","Richard Wright","Sigmund Freud","Carl Jung","Alfred Adler","William James","John Dewey","Bertrand Russell","Ludwig Wittgenstein","Albert Einstein","Isaac Newton","Charles Darwin","Galileo Galilei","Richard Feynman","Carl Sagan","Stephen Hawking","Marie Curie","Alan Turing","Ada Lovelace","Claude Shannon","Edsger W. Dijkstra","Donald Knuth","Vincent van Gogh","Leonardo da Vinci","Michelangelo","Pablo Picasso","Salvador Dalí","Andy Warhol","Ludwig van Beethoven","Wolfgang Amadeus Mozart","Johann Sebastian Bach","Frédéric Chopin","George Bernard Shaw","H. L. Mencken","Ambrose Bierce","Dorothy Parker","Fran Lebowitz","Woody Allen","Groucho Marx","Charlie Chaplin","Buster Keaton","Charles Bukowski","Henry Miller","Anaïs Nin","Sylvia Plath","Anne Sexton","Ted Hughes","Charlotte Brontë","Emily Brontë","Mary Shelley","Leo Rosten","Yogi Berra","Casey Stengel","Satchel Paige","Jimi Hendrix","Bob Dylan","John Lennon","Leonard Cohen","Tom Waits","Bruce Springsteen","W. C. Fields","Will Rogers","G. K. Chesterton","J. B. Priestley","Thomas Jefferson","John Adams","James Madison","Alexander Hamilton","Edmund Burke","Thomas Paine","Alexis de Tocqueville","John Stuart Mill","Henry Adams","Hannah Arendt","Simone de Beauvoir","Judith Butler","Susan Sontag","Germaine Greer","Noam Chomsky","Edward Said","Marshall McLuhan","Neil Postman","Umberto Eco","Italo Calvino","Primo Levi","Alberto Moravia","Milan Kundera","Václav Havel","Czesław Miłosz","Wisława Szymborska","J. M. Coetzee","Salman Rushdie","V. S. Naipaul","Chinua Achebe","Wole Soyinka","Stefan Zweig","Joseph Roth","Elias Canetti","Thomas Hobbes","John Locke","David Hume","Adam Smith","H. G. Wells","Jules Verne","Arthur Conan Doyle","Bram Stoker","Rudyard Kipling","Terence","Plautus","Juvenal","Horace","Ovid","Virgil","Lucretius","Catullus","Tacitus","Plutarch","Herodotus","Thucydides","Xenophon","Alexandre Dumas","Honoré de Balzac","Guy de Maupassant","Erich Maria Remarque","Denis Diderot","Marquis de Sade","Giacomo Casanova","Samuel Pepys","John Evelyn"]
topic_list = [t.strip() for t in """Love|Death|Wit|Courage|Money|Writing|Reading|Friendship|Time|Memory|Solitude|Hope|Regret|Failure|Art|Science|Nature|War|Justice|Power|Freedom|Work|Ambition|Youth|Old age|Family|Faith|Absurdity|Mind|Travel|Happiness|Sorrow|Anger|Fear|Wisdom|Knowledge|Truth|Lies|Language|Silence|Beauty|Music|Poetry|Politics|History|Religion|Philosophy|Mathematics|Creativity|Imagination|Childhood|Dreams|Sleep|Drinking|Food|Wine|Books|Education|Success|Wealth|Poverty|Greed|Envy|Kindness|Cruelty|Revenge|Forgiveness|Patience|Change|Progress|Technology|Computers|Internet|Media|Fame|Reputation|Humility|Pride|Honor|Duty|Loyalty|Betrayal|Marriage|Children|Mothers|Fathers|Heroes|Cowardice|Injustice|Law|Crime|Punishment|Government|Democracy|Tyranny|Revolution|Peace|Tolerance|Prejudice|Racism|Slavery|Equality|Liberty|Suicide|Immortality|God|Atheism|Prayer|Miracles|Doubt|Superstition|Reason|Logic|Paradox|Infinity|Existence|Consciousness|Identity|Hate|Jealousy|Loneliness|Anxiety|Madness|Health|Illness|Pain|Pleasure|Desire|Temptation|Virtue|Sin|Saints|Sinners|Quotations|Wikiquote""".split("|")]
pages = []
for x in topic_list + extra: 
    if x not in pages: pages.append(x)
print("pages", len(pages))

def fetch(title):
    fn = os.path.join(OUT, re.sub(r"[^A-Za-z0-9_-]", "_", title)[:120] + ".wiki")
    if os.path.exists(fn) and os.path.getsize(fn) > 0:
        return fn, 0
    url = "https://en.wikiquote.org/w/index.php?" + urllib.parse.urlencode({"title": title, "action": "raw"})
    req = urllib.request.Request(url, headers={"User-Agent": "quote-corpus/0.1 (personal project; polite)"})
    try:
        data = urllib.request.urlopen(req, timeout=30).read()
    except Exception as e:
        return fn, -1
    if b"#REDIRECT" in data[:200]:
        return fn, 0
    open(fn, "wb").write(data)
    return fn, 1

fetched = 0
with concurrent.futures.ThreadPoolExecutor(max_workers=2) as ex:
    for fn, st in ex.map(fetch, pages):
        fetched += 1
        if st == 1:
            time.sleep(0.5)
print("done", fetched, "cached files", len(os.listdir(OUT)))
