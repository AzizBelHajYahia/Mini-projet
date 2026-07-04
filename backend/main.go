package main

import (
	"database/sql"
	"fmt"
	"math/rand"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
	_ "github.com/go-sql-driver/mysql"
	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
)

// ==================== TYPES ====================

// Category représente une catégorie ou sous-catégorie affichée sur le site.
type Category struct {
	Name   string `json:"name"`
	Slug   string `json:"slug"`
	Parent string `json:"parent"`
}

// Product représente un produit tel que stocké en base et renvoyé par l'API.
type Product struct {
	ID           string  `json:"id"`
	Title        string  `json:"title"`
	Reference    string  `json:"reference"`
	Description  string  `json:"description"`
	Brand        string  `json:"brand"`
	Price        float64 `json:"price"`
	InStock      bool    `json:"in_stock"`
	ImageURL     string  `json:"image_url"`
	SourceURL    string  `json:"source_url"`
	CategorySlug string  `json:"category_slug"`
}

// ==================== DONNÉES STATIQUES ====================

// categories contient la liste complète définie dans le cahier des charges
// (sert à afficher le menu côté frontend, indépendamment de ce qui est scrapable).
var categories = []Category{
	// --- Informatique ---
	{Name: "Composants", Slug: "composants", Parent: "Informatique"},
	{Name: "Ordinateurs", Slug: "ordinateurs", Parent: "Informatique"},
	{Name: "Réseaux et connectivité", Slug: "reseaux-connectivite", Parent: "Informatique"},
	{Name: "Périphériques", Slug: "peripheriques", Parent: "Informatique"},
	{Name: "Stockages", Slug: "stockages", Parent: "Informatique"},

	// --- Téléphonie ---
	{Name: "Téléphones portables", Slug: "telephones-portables", Parent: "Téléphonie"},
	{Name: "Smartphones", Slug: "smartphones", Parent: "Téléphonie"},
	{Name: "Accessoires", Slug: "accessoires-telephonie", Parent: "Téléphonie"},
	{Name: "Téléphones fixes", Slug: "telephones-fixes", Parent: "Téléphonie"},
	{Name: "Smartwatch", Slug: "smartwatch", Parent: "Téléphonie"},

	// --- Santé & Beauté ---
	// NB: Tunisianet ne vend pas ces produits (pas de pharmacie/parapharmacie).
	// Ces slugs restent listés pour le frontend mais n'ont pas de source de scraping.
	{Name: "Toiletries", Slug: "toiletries", Parent: "Santé & Beauté"},
	{Name: "Moniteurs de santé", Slug: "moniteurs-sante", Parent: "Santé & Beauté"},
	{Name: "Bébé & enfants", Slug: "bebe-enfants", Parent: "Santé & Beauté"},
	{Name: "Pharmaceutiques & médicaments", Slug: "pharmaceutiques-medicaments", Parent: "Santé & Beauté"},
	{Name: "Produits pour soins personnels", Slug: "soins-personnels", Parent: "Santé & Beauté"},

	// --- Électroménager ---
	{Name: "Aspirateurs", Slug: "aspirateurs", Parent: "Électroménager"},
	{Name: "Machine à laver", Slug: "machine-a-laver", Parent: "Électroménager"},
	{Name: "Sèche-linge", Slug: "seche-linge", Parent: "Électroménager"},
	{Name: "Lave-vaisselle", Slug: "lave-vaisselle", Parent: "Électroménager"},
	{Name: "Fours", Slug: "fours", Parent: "Électroménager"},
}

// categorySources associe chaque slug scrapable à une ou plusieurs URL de
// catégorie Tunisianet (certaines de nos catégories regroupent plusieurs
// rubriques du site, ex: "Ordinateurs" = PC portables + PC de bureau).
// Un slug absent de cette map n'a pas d'équivalent sur Tunisianet.
var categorySources = map[string][]string{
	// --- Informatique ---
	"composants": {"https://www.tunisianet.com.tn/406-composant-informatique"},
	"ordinateurs": {
		"https://www.tunisianet.com.tn/701-ordinateur-de-bureau",
		"https://www.tunisianet.com.tn/702-ordinateur-portable",
	},
	"reseaux-connectivite": {
		"https://www.tunisianet.com.tn/438-reseau",
		"https://www.tunisianet.com.tn/349-cable-connectique-informatique",
	},
	"peripheriques": {"https://www.tunisianet.com.tn/700-accessoires-et-peripheriques"},
	"stockages": {
		"https://www.tunisianet.com.tn/669-disques-internes",
		"https://www.tunisianet.com.tn/313-disque-dur-externe-tunisie",
		"https://www.tunisianet.com.tn/314-cle-usb-tunisie",
		"https://www.tunisianet.com.tn/315-carte-memoire-tunisie",
		"https://www.tunisianet.com.tn/389-serveur-stockage-tunisie",
	},

	// --- Téléphonie ---
	"telephones-portables":   {"https://www.tunisianet.com.tn/377-telephone-portable-tunisie"},
	"smartphones":            {"https://www.tunisianet.com.tn/596-smartphone-tunisie"},
	"accessoires-telephonie": {"https://www.tunisianet.com.tn/378-accessoire-telephonie-mobile-tunisie"},
	"telephones-fixes":       {"https://www.tunisianet.com.tn/462-telephone-fixe"},
	"smartwatch":             {"https://www.tunisianet.com.tn/650-smartwatch"},

	// --- Santé & Beauté : pas de source, Tunisianet ne vend pas ces produits ---

	// --- Électroménager ---
	"aspirateurs":    {"https://www.tunisianet.com.tn/558-aspirateur-tunisie-vapeur"},
	"machine-a-laver": {"https://www.tunisianet.com.tn/528-machine-a-laver"},
	"seche-linge":    {"https://www.tunisianet.com.tn/741-seche-linge"},
	"lave-vaisselle": {"https://www.tunisianet.com.tn/541-lave-vaisselle-tunisie"},
	"fours": {
		"https://www.tunisianet.com.tn/737-four-encastrable",
		"https://www.tunisianet.com.tn/564-mini-four-electrique",
		"https://www.tunisianet.com.tn/742-micro-onde",
	},
}

// scrapableSlugsInOrder donne un ordre stable pour /api/scrape/all (pratique
// pour lire les logs et éviter de cogner le site dans un ordre aléatoire).
var scrapableSlugsInOrder = []string{
	"composants", "ordinateurs", "reseaux-connectivite", "peripheriques", "stockages",
	"telephones-portables", "smartphones", "accessoires-telephonie", "telephones-fixes", "smartwatch",
	"aspirateurs", "machine-a-laver", "seche-linge", "lave-vaisselle", "fours",
}

// ==================== BASE DE DONNÉES ====================

var db *sql.DB

// connectDB ouvre la connexion MySQL (XAMPP) et vérifie qu'elle répond.
func connectDB() {
	dsn := "root:@tcp(127.0.0.1:3306)/mini_projet?parseTime=true"

	var err error
	db, err = sql.Open("mysql", dsn)
	if err != nil {
		panic("connexion DB échouée: " + err.Error())
	}

	if err := db.Ping(); err != nil {
		panic("ping DB échoué: " + err.Error())
	}

	println("Connecté à MySQL avec succès")
}

// saveProducts insère ou met à jour les produits scrapés (upsert — idempotent,
// relancer le scraper plusieurs fois ne crée jamais de doublons).
func saveProducts(products []Product) error {
	if len(products) == 0 {
		return nil
	}

	query := `
		INSERT INTO products (id, title, reference_code, description, brand, price, in_stock, image_url, source_url, category_slug)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			title = VALUES(title), reference_code = VALUES(reference_code),
			description = VALUES(description), brand = VALUES(brand),
			price = VALUES(price), in_stock = VALUES(in_stock),
			image_url = VALUES(image_url), source_url = VALUES(source_url),
			category_slug = VALUES(category_slug)
	`

	for _, p := range products {
		_, err := db.Exec(query, p.ID, p.Title, p.Reference, p.Description, p.Brand, p.Price, p.InStock, p.ImageURL, p.SourceURL, p.CategorySlug)
		if err != nil {
			return fmt.Errorf("upsert produit %s échoué: %w", p.ID, err)
		}
	}
	return nil
}

// ==================== SCRAPER ====================

var priceRegex = regexp.MustCompile(`[\d,]+`)

// cleanPrice convertit "139,000 DT" -> 139.0 (float64).
// La virgule est un séparateur décimal ici (locale fr-TN), pas un séparateur de milliers.
func cleanPrice(raw string) float64 {
	match := priceRegex.FindString(raw)
	if match == "" {
		return 0
	}
	normalized := strings.ReplaceAll(match, ",", ".")
	value, err := strconv.ParseFloat(normalized, 64)
	if err != nil {
		return 0
	}
	return value
}

var httpClient = &http.Client{
	Timeout: 30 * time.Second,
}

// jitter ajoute ±30 % de variation aléatoire à une durée pour éviter les
// patterns de requêtes trop réguliers qui déclenchent les anti-bots.
func jitter(d time.Duration) time.Duration {
	v := float64(d)
	return time.Duration(v * (0.7 + rand.Float64()*0.6)) // [0.7 .. 1.3]
}

// scrapeCategoryPage extrait tous les produits d'UNE page de catégorie.
// Réutilise exactement les sélecteurs confirmés lors de notre reconnaissance sur Tunisianet.
func scrapeCategoryPage(baseURL string, page int, categorySlug string) ([]Product, error) {
	url := fmt.Sprintf("%s?page=%d", baseURL, page)

	var resp *http.Response
	var err error

	// Recul exponentiel : 5s, 15s, 30s, 60s, 120s (avec ±30 % de jitter).
	backoffs := []time.Duration{5, 15, 30, 60, 120}
	maxRetries := len(backoffs)

	for attempt := 1; attempt <= maxRetries; attempt++ {
		req, reqErr := http.NewRequest("GET", url, nil)
		if reqErr != nil {
			return nil, reqErr
		}
		// En-têtes imitant un vrai navigateur Chrome pour minimiser les blocages.
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36")
		req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8")
		req.Header.Set("Accept-Language", "fr-TN,fr;q=0.9,fr-FR;q=0.8,en-US;q=0.7,en;q=0.6")
		// NB: on NE fixe PAS Accept-Encoding volontairement. Si on le fait, le
		// Transport de Go désactive sa décompression gzip automatique et
		// goquery se retrouve à parser des octets gzip bruts comme du HTML,
		// ce qui donne 0 correspondance de sélecteur sur toutes les pages.
		req.Header.Set("Referer", "https://www.tunisianet.com.tn/")
		req.Header.Set("Connection", "keep-alive")
		req.Header.Set("Cache-Control", "max-age=0")
		req.Header.Set("Upgrade-Insecure-Requests", "1")
		req.Header.Set("sec-ch-ua", `"Chromium";v="124", "Google Chrome";v="124", "Not-A.Brand";v="99"`)
		req.Header.Set("sec-ch-ua-mobile", "?0")
		req.Header.Set("sec-ch-ua-platform", `"Windows"`)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Sec-Fetch-Mode", "navigate")
		req.Header.Set("Sec-Fetch-User", "?1")
		req.Header.Set("Sec-Fetch-Dest", "document")

		resp, err = httpClient.Do(req)
		if err == nil {
			if resp.StatusCode == http.StatusOK {
				break
			}
			resp.Body.Close()
			if resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusTooManyRequests {
				if attempt == maxRetries {
					err = fmt.Errorf("statut HTTP %d pour %s après %d essais", resp.StatusCode, url, maxRetries)
					resp = nil
					break
				}
				sleepTime := jitter(backoffs[attempt-1] * time.Second)
				fmt.Printf("[Scraper] Statut HTTP %d sur la page %d, nouvel essai dans %v (essai %d/%d)...\n", resp.StatusCode, page, sleepTime.Round(time.Millisecond), attempt, maxRetries)
				time.Sleep(sleepTime)
				continue
			}
			return nil, fmt.Errorf("statut HTTP %d pour %s", resp.StatusCode, url)
		}

		// Erreur réseau / timeout
		if attempt == maxRetries {
			break
		}
		sleepTime := jitter(backoffs[attempt-1] * time.Second)
		fmt.Printf("[Scraper] Erreur réseau sur la page %d: %v, nouvel essai dans %v (essai %d/%d)...\n", page, err, sleepTime.Round(time.Millisecond), attempt, maxRetries)
		time.Sleep(sleepTime)
	}

	if err != nil {
		return nil, fmt.Errorf("requête échouée après %d essais: %w", maxRetries, err)
	}
	if resp == nil {
		return nil, fmt.Errorf("réponse vide après %d essais pour %s", maxRetries, url)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("statut HTTP %d pour %s après %d essais", resp.StatusCode, url, maxRetries)
	}
	defer resp.Body.Close()

	doc, err := goquery.NewDocumentFromReader(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("parsing HTML échoué: %w", err)
	}

	var products []Product

	doc.Find("div.thumbnail-container").Each(func(i int, card *goquery.Selection) {
		idInput := card.Find(`input[id^="hit_id"]`).First()
		productID, _ := idInput.Attr("value")
		if productID == "" {
			return
		}

		titleLink := card.Find(`h2.product-title a[itemprop="name"]`).First()
		if titleLink.Length() == 0 {
			titleLink = card.Find("h2.product-title a").First()
		}
		title := strings.TrimSpace(titleLink.Text())
		productURL, _ := titleLink.Attr("href")

		reference := strings.Trim(strings.TrimSpace(card.Find("span.product-reference").Text()), "[]")

		descRaw := card.Find(`[itemprop="description"] a`).First().Text()
		description := strings.Join(strings.Fields(descRaw), " ")

		brand, _ := card.Find("div.product-manufacturer img").Attr("alt")

		stockClass, _ := card.Find("#stock_availability span").Attr("class")
		inStock := strings.Contains(stockClass, "in-stock")

		priceText := card.Find(`span[itemprop="price"]`).First().Text()
		price := cleanPrice(priceText)

		imgTag := card.Find("a.product-thumbnail img").First()
		imageURL, exists := imgTag.Attr("data-full-size-image-url")
		if !exists || imageURL == "" {
			imageURL, _ = imgTag.Attr("src")
		}

		products = append(products, Product{
			ID:           productID,
			Title:        title,
			Reference:    reference,
			Description:  description,
			Brand:        brand,
			Price:        price,
			InStock:      inStock,
			ImageURL:     imageURL,
			SourceURL:    productURL,
			CategorySlug: categorySlug,
		})
	})

	return products, nil
}

// scrapeAllPages boucle sur toutes les pages d'une URL de catégorie.
// S'arrête soit sur une page vide, soit quand la page renvoyée est identique
// à la précédente (certains sites PrestaShop renvoient la dernière page valide
// en boucle au lieu d'un tableau vide au-delà du nombre réel de pages).
func scrapeAllPages(baseURL string, categorySlug string, maxPages int) ([]Product, error) {
	var all []Product
	var lastFirstID string

	for page := 1; page <= maxPages; page++ {
		products, err := scrapeCategoryPage(baseURL, page, categorySlug)
		if err != nil {
			// Si on a déjà récupéré des produits, on s'arrête gracieusement au lieu de rejeter tout le travail déjà fait.
			if len(all) > 0 {
				fmt.Printf("[Scraper] Arrêt gracieux suite à une erreur sur la page %d de %s: %v. %d produits déjà récupérés.\n", page, baseURL, err, len(all))
				break
			}
			return nil, err
		}
		if len(products) == 0 {
			break // vraie fin : page réellement vide
		}

		currentFirstID := products[0].ID
		if currentFirstID == lastFirstID {
			break // fausse page : identique à la précédente, on a dépassé la fin réelle
		}
		lastFirstID = currentFirstID

		all = append(all, products...)
		// Pause aléatoire entre 2 s et 4 s entre les pages pour limiter le risque de blocage.
		time.Sleep(jitter(3 * time.Second))
	}
	return all, nil
}

// scrapeCategory scrape TOUTES les URL sources rattachées à un slug donné et
// dédoublonne par ID produit (utile quand une catégorie regroupe plusieurs
// rubriques Tunisianet, ex: "ordinateurs" = bureau + portable).
func scrapeCategory(slug string, maxPagesPerSource int) ([]Product, error) {
	sources, ok := categorySources[slug]
	if !ok || len(sources) == 0 {
		return nil, fmt.Errorf("aucune source de scraping configurée pour la catégorie %q (probablement absente du catalogue Tunisianet)", slug)
	}

	seen := make(map[string]bool)
	var all []Product

	for _, sourceURL := range sources {
		products, err := scrapeAllPages(sourceURL, slug, maxPagesPerSource)
		if err != nil {
			// Une source qui échoue ne doit pas bloquer les autres sources de la même catégorie.
			fmt.Printf("[Scraper] Échec sur la source %s (catégorie %s): %v\n", sourceURL, slug, err)
			continue
		}
		for _, p := range products {
			if !seen[p.ID] {
				seen[p.ID] = true
				all = append(all, p)
			}
		}
		time.Sleep(1500 * time.Millisecond) // délai entre deux sous-rubriques
	}

	return all, nil
}

// ==================== MAIN ====================

func main() {
	connectDB()
	defer db.Close()

	e := echo.New()

	// Autoriser les requêtes cross-origin depuis le frontend Next.js (localhost:3000).
	e.Use(middleware.CORSWithConfig(middleware.CORSConfig{
		AllowOrigins: []string{"http://localhost:3000", "http://127.0.0.1:3000"},
		AllowMethods: []string{http.MethodGet, http.MethodPost, http.MethodOptions},
		AllowHeaders: []string{echo.HeaderOrigin, echo.HeaderContentType, echo.HeaderAccept},
	}))

	e.GET("/", func(c echo.Context) error {
		return c.String(http.StatusOK, "Hello, mini-projet!")
	})

	e.GET("/api/categories", func(c echo.Context) error {
		return c.JSON(http.StatusOK, categories)
	})

	e.GET("/api/search", func(c echo.Context) error {
		query := c.QueryParam("q")
		categorySlug := c.QueryParam("category")

		sqlQuery := `
			SELECT id, title, reference_code, description, brand, price, in_stock, image_url, source_url, category_slug
			FROM products
			WHERE title LIKE ?
		`
		args := []interface{}{"%" + query + "%"}

		if categorySlug != "" {
			sqlQuery += " AND category_slug = ?"
			args = append(args, categorySlug)
		}

		rows, err := db.Query(sqlQuery, args...)
		if err != nil {
			return c.JSON(http.StatusInternalServerError, echo.Map{"error": "recherche échouée"})
		}
		defer rows.Close()

		var results []Product
		for rows.Next() {
			var p Product
			err := rows.Scan(&p.ID, &p.Title, &p.Reference, &p.Description, &p.Brand, &p.Price, &p.InStock, &p.ImageURL, &p.SourceURL, &p.CategorySlug)
			if err != nil {
				return c.JSON(http.StatusInternalServerError, echo.Map{"error": "lecture résultat échouée"})
			}
			results = append(results, p)
		}

		if results == nil {
			results = []Product{}
		}

		return c.JSON(http.StatusOK, echo.Map{
			"query":   query,
			"count":   len(results),
			"results": results,
		})
	})

	e.GET("/api/products/:id", func(c echo.Context) error {
		id := c.Param("id")

		sqlQuery := `
			SELECT id, title, reference_code, description, brand, price, in_stock, image_url, source_url, category_slug
			FROM products
			WHERE id = ?
		`
		row := db.QueryRow(sqlQuery, id)

		var p Product
		err := row.Scan(&p.ID, &p.Title, &p.Reference, &p.Description, &p.Brand, &p.Price, &p.InStock, &p.ImageURL, &p.SourceURL, &p.CategorySlug)

		if err == sql.ErrNoRows {
			return c.JSON(http.StatusNotFound, echo.Map{"error": "produit introuvable"})
		}
		if err != nil {
			return c.JSON(http.StatusInternalServerError, echo.Map{"error": "erreur base de données"})
		}

		return c.JSON(http.StatusOK, p)
	})

	// ---------- Scraping d'UNE catégorie ----------
	// ex: POST /api/scrape/machine-a-laver
	scrapeOneCategory := func(c echo.Context) error {
		slug := c.Param("slug")

		if _, ok := categorySources[slug]; !ok {
			return c.JSON(http.StatusNotFound, echo.Map{
				"error": fmt.Sprintf("pas de source de scraping pour la catégorie %q", slug),
			})
		}

		products, err := scrapeCategory(slug, 50)
		if err != nil {
			return c.JSON(http.StatusInternalServerError, echo.Map{"error": err.Error()})
		}

		if err := saveProducts(products); err != nil {
			return c.JSON(http.StatusInternalServerError, echo.Map{"error": err.Error()})
		}

		return c.JSON(http.StatusOK, echo.Map{
			"category":       slug,
			"products_saved": len(products),
		})
	}
	e.GET("/api/scrape/:slug", scrapeOneCategory)
	e.POST("/api/scrape/:slug", scrapeOneCategory)

	// ---------- Scraping de TOUTES les catégories (asynchrone) ----------
	// Le job tourne en arrière-plan pour ne pas bloquer la connexion HTTP.
	// Appelez GET /api/scrape/all/status pour suivre la progression.
	type jobStatus struct {
		Running bool       `json:"running"`
		Total   int        `json:"total_products_saved"`
		Current string     `json:"current_category,omitempty"`
		Done    bool       `json:"done"`
		Results []echo.Map `json:"categories,omitempty"`
	}
	var (
		jobMu    sync.Mutex
		jobState = &jobStatus{}
	)

	scrapeAllCategories := func(c echo.Context) error {
		jobMu.Lock()
		if jobState.Running {
			jobMu.Unlock()
			return c.JSON(http.StatusConflict, echo.Map{"error": "un scraping est déjà en cours"})
		}
		// Réinitialiser l'état
		*jobState = jobStatus{Running: true}
		jobMu.Unlock()

		go func() {
			for _, slug := range scrapableSlugsInOrder {
				fmt.Printf("[Scraper] === Démarrage catégorie %q ===\n", slug)

				jobMu.Lock()
				jobState.Current = slug
				jobMu.Unlock()

				products, err := scrapeCategory(slug, 50)
				if err != nil {
					jobMu.Lock()
					jobState.Results = append(jobState.Results, echo.Map{"category": slug, "error": err.Error()})
					jobMu.Unlock()
					continue
				}

				if err := saveProducts(products); err != nil {
					jobMu.Lock()
					jobState.Results = append(jobState.Results, echo.Map{"category": slug, "error": err.Error()})
					jobMu.Unlock()
					continue
				}

				jobMu.Lock()
				jobState.Total += len(products)
				jobState.Results = append(jobState.Results, echo.Map{"category": slug, "products_saved": len(products)})
				jobMu.Unlock()

				time.Sleep(jitter(4 * time.Second)) // pause aléatoire entre catégories
			}

			jobMu.Lock()
			jobState.Running = false
			jobState.Done = true
			jobState.Current = ""
			jobMu.Unlock()
			fmt.Println("[Scraper] === Toutes les catégories terminées ===")
		}()

		return c.JSON(http.StatusAccepted, echo.Map{
			"message":    "scraping démarré en arrière-plan",
			"status_url": "/api/scrape/all/status",
		})
	}
	e.GET("/api/scrape/all", scrapeAllCategories)
	e.POST("/api/scrape/all", scrapeAllCategories)

	// GET /api/scrape/all/status — progression du job en cours
	e.GET("/api/scrape/all/status", func(c echo.Context) error {
		jobMu.Lock()
		snap := *jobState
		jobMu.Unlock()
		return c.JSON(http.StatusOK, snap)
	})

	e.Logger.Fatal(e.Start(":8081"))
}