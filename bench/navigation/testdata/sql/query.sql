WITH products AS (
    SELECT p.product_id AS sku, p.title
    FROM shop.products AS p
    WHERE p.product_id > 0
)
SELECT products.sku
FROM products;

SELECT p.title FROM archive.products AS p;
SELECT title FROM products;
SELECT title FROM shop.products a
JOIN archive.products b ON a.product_id = b.product_id;
