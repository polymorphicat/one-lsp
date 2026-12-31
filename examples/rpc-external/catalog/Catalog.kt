package shop

import org.springframework.web.bind.annotation.GetMapping
import org.springframework.web.bind.annotation.PathVariable
import org.springframework.web.bind.annotation.RestController

interface PricingClient {
    fun quote(id: String): Long
}

@RestController
class Catalog(private val pricing: PricingClient) {
    @GetMapping("/items/{id}")
    fun item(@PathVariable id: String): Long {
        return pricing.quote(id)
    }
}
